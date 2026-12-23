package leader

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ServiceAccountDir has the token, the CA and the namespace that
// Kubernetes mounts in a pod.
const ServiceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"

// labelRetry is the time between two tries of a label change.
const labelRetry = 5 * time.Second

// PodLabel sets a label on the own pod while the process leads, and
// removes it while it is a standby, so that a Service can select the
// leader (docs/high-availability.md#kubernetes).
type PodLabel struct {
	key, pod, url, dir string
	client             *http.Client
	want               chan bool
}

// NewPodLabel returns the label key of the own pod. dir is
// ServiceAccountDir. It fails outside Kubernetes.
func NewPodLabel(key, dir string) (*PodLabel, error) {
	host := os.Getenv("KUBERNETES_SERVICE_HOST")
	if host == "" {
		return nil, errors.New("cluster.leader_election.pod_label: this process does not run in Kubernetes")
	}
	ns, err := os.ReadFile(filepath.Join(dir, "namespace"))
	if err != nil {
		return nil, fmt.Errorf("cluster.leader_election.pod_label: the pod needs its service account token: %w", err)
	}
	ca, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		return nil, fmt.Errorf("cluster.leader_election.pod_label: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("cluster.leader_election.pod_label: no certificate in ca.crt")
	}
	// The host name of a pod is cut to 63 characters: POD_NAME wins.
	hostname, _ := os.Hostname()
	pod := cmp.Or(os.Getenv("POD_NAME"), hostname)
	addr := net.JoinHostPort(host, cmp.Or(os.Getenv("KUBERNETES_SERVICE_PORT"), "443"))
	return &PodLabel{
		key: key, pod: pod, dir: dir,
		url: "https://" + addr + "/api/v1/namespaces/" + url.PathEscape(strings.TrimSpace(string(ns))) +
			"/pods/" + url.PathEscape(pod),
		client: &http.Client{
			Timeout:   labelRetry,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}},
		},
		want: make(chan bool, 1),
	}, nil
}

// Set tells Run the new state; it does not wait. Only one goroutine calls
// it. A nil PodLabel does nothing.
func (p *PodLabel) Set(leads bool) {
	if p == nil {
		return
	}
	select {
	case <-p.want: // an older state that Run did not take
	default:
	}
	p.want <- leads
}

// Run changes the label after each Set until ctx ends, and tries again
// after an error.
func (p *PodLabel) Run(ctx context.Context) {
	var leads bool
	var retry <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case leads = <-p.want:
		case <-retry:
		}
		retry = nil
		if err := p.patch(ctx, leads); err != nil {
			slog.WarnContext(ctx, "leader election: the pod label", "pod", p.pod, "label", p.key, "err", err)
			retry = time.After(labelRetry)
			continue
		}
		slog.InfoContext(ctx, "leader election: pod label changed", "pod", p.pod, "label", p.key, "leader", leads)
	}
}

func (p *PodLabel) patch(ctx context.Context, leads bool) error {
	var v any // null removes the label
	if leads {
		v = "true"
	}
	body, err := json.Marshal(map[string]any{"metadata": map[string]any{"labels": map[string]any{p.key: v}}})
	if err != nil {
		return err
	}
	// Kubernetes renews the token file.
	token, err := os.ReadFile(filepath.Join(p.dir, "token"))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, p.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/merge-patch+json")
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("the Kubernetes API answered %s: %s", resp.Status, bytes.TrimSpace(msg))
	}
	return nil
}
