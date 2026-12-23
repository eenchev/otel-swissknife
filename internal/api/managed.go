package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/opampclient"
)

// The sections of the config that an OpAMP server manages are read-only
// in the API, and thus in the UI and the MCP tools. On Main, a config from
// the OpAMP server is a publish of the cluster-wide settings
// (docs/opamp-client.md).

// secProcessors is the section of the transforms and filters.
const secProcessors = "processors"

// opampActor is the actor of a publish of the OpAMP server in the audit.
const opampActor = "opamp"

// remoteTries is how often Main tries a publish again when a user changed
// the settings at the same time.
const remoteTries = 3

// opampClientAnswer is the state of the OpAMP client.
type opampClientAnswer struct {
	// Enabled is false when the config has no opamp.client.
	Enabled bool `json:"enabled"`
	// Managed are the sections that the OpAMP server manages: they are
	// read-only here. Sections are all sections that it can manage.
	Managed  []string `json:"managed"`
	Sections []string `json:"sections"`
	opampclient.Status
}

func (s *Server) opampClient(*http.Request) (opampClientAnswer, error) {
	out := opampClientAnswer{Managed: append([]string{}, s.Managed()...), Sections: config.RemoteSections()}
	if s.OpAMPClient != nil {
		out.Enabled, out.Status = true, s.OpAMPClient()
	}
	return out, nil
}

// unmanaged refuses a change of a section that an OpAMP server manages.
// Use it inside autosaved: a config of the OpAMP server then waits.
func unmanaged[A any](s *Server, section string, fn func(*http.Request) (A, error)) func(*http.Request) (A, error) {
	return func(r *http.Request) (A, error) {
		if err := s.Unmanaged(section); err != nil {
			var zero A
			return zero, err
		}
		return fn(r)
	}
}

// settingsManaged refuses a change of the answer mode or of the service
// attributes when an OpAMP server manages it. The UI sends the two fields
// together: a value that does not change is good.
func (s *Server) settingsManaged(r *http.Request, b settingsBody) error {
	if len(s.Managed()) == 0 {
		return nil
	}
	cur, err := s.settings(r)
	if err != nil {
		return err
	}
	if b.ResponseMode != "" && b.ResponseMode != cur.ResponseMode {
		if err := s.Unmanaged("response_mode"); err != nil {
			return err
		}
	}
	if b.ServiceAttributes != nil && !slices.Equal(b.ServiceAttributes, cur.ServiceAttributes) {
		return s.Unmanaged("service_attributes")
	}
	return nil
}

// unmanaged refuses a publish that changes a section that the OpAMP server
// manages. The overrides of an instance must not set such a section, but
// can remove it.
func (s *Server) unmanaged(ctx context.Context, set settingsSet, id string, next config.DesiredSettings) error {
	managed := s.Managed()
	if len(managed) == 0 {
		return nil
	}
	cur, _, err := set.d.Read(ctx, id)
	if err != nil {
		return err
	}
	has := next.Sections()
	for _, f := range cluster.ChangedFields(cur.Settings, next) {
		f = config.SectionOf(f)
		if id != "" && !slices.Contains(has, f) {
			continue
		}
		if slices.Contains(managed, f) {
			return s.Unmanaged(f)
		}
	}
	return nil
}

// remoteChange is a new version of the cluster-wide settings of a role.
type remoteChange struct {
	set  settingsSet
	cur  cluster.Desired
	next config.DesiredSettings
	note cluster.Note
}

// PublishRemote publishes the settings that an OpAMP server sent to the
// ingestors and the analyzers, as a change in the UI does: Main and each
// running instance check them first. It publishes for the two roles or for
// none. The sections that the earlier config had and set does not have go
// back to the config files.
func (s *Server) PublishRemote(ctx context.Context, set config.DesiredSettings) error {
	before, own := s.Managed(), s.AppliedRemote()
	// The own logs and metrics of Main first: they need no publish.
	if err := s.ApplyRemote(set); err != nil { //nolint:contextcheck // a listener stops with its own timeout
		return err
	}
	// Lock all sections: a user cannot change them in the meantime.
	s.SetManaged(append(slices.Clone(before), set.Sections()...))
	err := s.publishRemote(ctx, set, before)
	for try := 1; try < remoteTries && errors.Is(err, cluster.ErrStale); try++ {
		err = s.publishRemote(ctx, set, before)
	}
	if err == nil {
		s.SetManaged(set.Sections())
		return nil
	}
	if uerr := s.ApplyRemote(own); uerr != nil { //nolint:contextcheck // a listener stops with its own timeout
		slog.ErrorContext(ctx, "opamp client: apply the earlier settings of Main again", "err", uerr)
	}
	s.SetManaged(before)
	return err
}

func (s *Server) publishRemote(ctx context.Context, set config.DesiredSettings, drop []string) error {
	var changes []remoteChange
	for _, role := range []settingsSet{s.ingestorSettings(), s.analyzerSettings()} {
		cur, _, err := role.d.Read(ctx, "")
		if err != nil {
			return retry(err)
		}
		ch := remoteChange{set: role, cur: cur, next: cur.Settings.Overlay(role.role, set, drop)}
		if cluster.HashSettings(ch.next) == cluster.HashSettings(cur.Settings) {
			continue
		}
		if err := checkOnDefault(role.role, ch.next, config.DesiredSettings{}); err != nil {
			return err
		}
		b := desiredBody{Version: cur.Version, Settings: ch.next}
		if ch.note, err = s.checkCandidate(ctx, role, b, opampActor); err != nil {
			return remoteError(err)
		}
		changes = append(changes, ch)
	}
	for i, ch := range changes {
		if _, err := ch.set.d.WriteNoted(ctx, "", ch.cur.Version, ch.next, ch.note, time.Now()); err != nil {
			undoRemote(ctx, changes[:i])
			return retry(err)
		}
	}
	return nil
}

// undoRemote publishes the earlier settings again: the publish for the
// other role failed.
func undoRemote(ctx context.Context, done []remoteChange) {
	for _, ch := range done {
		note := ch.note
		note.Preflight = ""
		if _, err := ch.set.d.WriteNoted(ctx, "", ch.cur.Version+1, ch.cur.Settings, note, time.Now()); err != nil {
			slog.ErrorContext(ctx, "opamp client: publish the earlier settings again", "role", ch.set.role, "err", err)
		}
	}
}

// retry marks an error of the shared storage, or a change of a user at the
// same time, that can go away.
func retry(err error) error { return fmt.Errorf("%w (%w)", err, opampclient.ErrRetry) }

// remoteError tells why the preflight failed: the answer of each instance.
// An instance that did not answer can answer later.
func remoteError(err error) error {
	var pe preflightError
	if !errors.As(err, &pe) {
		return retry(err)
	}
	rejected := false
	var why []string
	for _, m := range pe.pf.Members {
		if m.State == cluster.PreflightOK {
			continue
		}
		rejected = rejected || m.State == cluster.PreflightRejected
		text := m.Instance + ": " + m.State
		if m.Error != "" {
			text += ": " + m.Error
		}
		why = append(why, text)
	}
	err = errors.New("the check on the running instances failed, nothing is published: " + strings.Join(why, "; "))
	if rejected {
		return err
	}
	return retry(err)
}

// PublishedInSync tells whether the published settings are the ones of the
// last config of the OpAMP server: the next leader then does not need it
// again.
func (s *Server) PublishedInSync(ctx context.Context, set config.DesiredSettings) (bool, error) {
	for _, role := range []settingsSet{s.ingestorSettings(), s.analyzerSettings()} {
		cur, _, err := role.d.Read(ctx, "")
		if err != nil {
			return false, err
		}
		if cluster.HashSettings(cur.Settings.Overlay(role.role, set, nil)) != cluster.HashSettings(cur.Settings) {
			return false, nil
		}
	}
	return true, nil
}

// EffectiveConfig is the config that runs now as YAML, with the secrets
// redacted. On Main, it has the settings that Main published.
func (s *Server) EffectiveConfig(ctx context.Context) ([]byte, error) {
	if s.Desired == nil {
		return s.ConfigYAML()
	}
	ing, _, err := s.Desired.Read(ctx, "")
	if err != nil {
		return nil, err
	}
	an, _, err := s.AnalyzerDesired.Read(ctx, "")
	if err != nil {
		return nil, err
	}
	return yaml.Marshal(s.LiveConfig().Published(ing.Settings, an.Settings).Redacted())
}
