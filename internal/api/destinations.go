package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"time"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/conntest"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
)

func (s *Server) destinationRoutes(h route) {
	h("GET /api/v1/destinations",
		do("List the destinations and the answer mode", s.listDestinations).withQuery("instance"))
	h("POST /api/v1/destinations", withBody[config.Destination](
		do("Add a black hole destination. On Main: to the ingestor in instance",
			orDesired(s, s.mainCreateDestination, autosaved(s, s.createDestination))).withQuery("instance")))
	h("PUT /api/v1/destinations/{name}", withBody[config.Destination](
		do("Change a destination (not its address or credentials). On Main: of the ingestor in instance",
			orDesired(s, s.mainUpdateDestination, autosaved(s, s.updateDestination))).withQuery("instance")))
	h("DELETE /api/v1/destinations/{name}",
		do("Remove a destination. On Main: only a black hole that Main added to the ingestor in instance",
			orDesired(s, s.mainDeleteDestination, autosaved(s, s.deleteDestination))).withQuery("instance"))
	h("GET /api/v1/destinations/{name}/batches",
		do("List the recent batches of a destination with the backend's answer, newest first. On Main: of the "+
			"ingestor in instance, or of a running ingestor that has the destination", s.destinationBatches).
			withQuery("instance"))
	h("POST /api/v1/destinations/{name}/test",
		do("Test the connection to a destination, step by step. On Main: from the ingestor in instance, or "+
			"from a running ingestor that has the destination", s.testDestination).withQuery("instance"))
	h("POST /api/v1/destinations/{name}/{action}",
		do("Enable or disable a destination (action: enable, disable). On Main: of the ingestor in instance",
			orDesired(s, s.mainDestinationAction, autosaved(s, s.destinationAction))).withQuery("instance"))
}

func (s *Server) listDestinations(r *http.Request) (app.DestinationList, error) {
	if a, ok, err := fromIngestor[app.DestinationList](s, r, app.PartDestinations); ok {
		for i := range a.Destinations {
			s.hideHistograms(&a.Destinations[i])
		}
		return a, err
	}
	return s.DestinationList(), nil
}

// hideHistograms removes the histograms of an ingestor, which always keeps
// them, while the group destination_histograms is off on Main.
func (s *Server) hideHistograms(st *forwarder.Status) {
	if !s.HistogramsOn() {
		st.Histograms = nil
	}
}

func (s *Server) destinationBatches(r *http.Request) (batchesAnswer, error) {
	if s.Remote != nil {
		var a batchesAnswer
		ing, err := s.remoteDestination(r, cluster.KindDestinationBatches, &a)
		a.Ingestor = ing
		return a, err
	}
	b, err := s.P.Forward.Batches(r.PathValue("name"))
	return batchesAnswer{Batches: b}, err
}

// remoteDestination runs a destination command on an ingestor (Main) and
// decodes its report into out. It returns the ingestor.
func (s *Server) remoteDestination(r *http.Request, kind string, out any) (string, error) {
	ing, rep, err := s.Remote.Destination(r.Context(), kind, r.URL.Query().Get("instance"), r.PathValue("name"))
	if errors.Is(err, forwarder.ErrNotFound) {
		return ing, err
	}
	if err != nil {
		return ing, remoteFailed(err)
	}
	if err := json.Unmarshal(rep, out); err != nil {
		return ing, fmt.Errorf("the answer of ingestor %s: %w", ing, err)
	}
	return ing, nil
}

// errLocked is the answer to a change of an endpoint: endpoints come only
// from the config file.
var errLocked = httpError{http.StatusForbidden, "endpoints come from the config file: " +
	"edit the file and reload the config (SIGHUP, or Reload in the UI)"}

// createDestination adds a black hole destination; other destinations come
// only from the config file.
func (s *Server) createDestination(r *http.Request) (forwarder.Status, error) {
	var d config.Destination
	if err := decode(r, &d); err != nil {
		return forwarder.Status{}, err
	}
	if d.Type != config.TypeBlackhole {
		return forwarder.Status{}, errLocked
	}
	st, err := s.P.Forward.Add(d)
	if err != nil {
		return forwarder.Status{}, badRequest(err)
	}
	return st, nil
}

func (s *Server) updateDestination(r *http.Request) (forwarder.Status, error) {
	name := r.PathValue("name")
	var d config.Destination
	if err := decode(r, &d); err != nil {
		return forwarder.Status{}, err
	}
	s.keepSecrets(name, &d)
	cur, ok := s.P.Forward.Config(name)
	if !ok {
		return forwarder.Status{}, forwarder.ErrNotFound
	}
	if !mayBecome(cur, d) {
		return forwarder.Status{}, errLocked
	}
	st, err := s.P.Forward.Update(name, d)
	if err != nil && !errors.Is(err, forwarder.ErrNotFound) {
		return forwarder.Status{}, badRequest(err)
	}
	return st, err
}

// mayBecome reports whether the API can change cur to d. A black hole has
// no identity to keep, but a real destination must not become one: that
// would stop its data from the API alone.
func mayBecome(cur, d config.Destination) bool {
	return (d.Type == config.TypeBlackhole && cur.Type == config.TypeBlackhole) || sameEndpoint(cur, d)
}

// sameEndpoint reports whether b has the identity of a: where it sends
// (type, endpoint, protocol, load-balancing backends, Kafka brokers) and
// how it signs in (TLS, headers, SASL). Only these come from the config
// file alone; all other settings can change at runtime.
func sameEndpoint(a, b config.Destination) bool {
	return reflect.DeepEqual(destIdentity(a), destIdentity(b))
}

type identity struct {
	Type, Endpoint, Protocol string
	TLS                      config.TLS
	Headers                  map[string]string
	LBEndpoints              []string
	LBDNS                    string
	Kafka                    any
}

func destIdentity(d config.Destination) identity {
	_ = d.Normalize()
	id := identity{
		Type: d.Type, Endpoint: d.Endpoint, Protocol: d.Protocol, TLS: d.TLS, Headers: d.Headers,
		Kafka: kafkaIdentity(d.Kafka),
	}
	if len(id.Headers) == 0 {
		id.Headers = nil
	}
	if lb := d.LoadBalance; lb != nil {
		id.LBEndpoints, id.LBDNS = lb.Endpoints, lb.DNS
	}
	return id
}

// kafkaIdentity is where a Kafka client connects and how it signs in.
func kafkaIdentity(k *config.Kafka) any {
	if k == nil {
		return nil
	}
	return struct {
		Brokers  []string
		ClientID string
		TLS      *config.TLS
		SASL     *config.KafkaSASL
	}{k.Brokers, k.ClientID, k.TLS, k.SASL}
}

// testTimeout bounds a connection test.
const testTimeout = 20 * time.Second

// keepSecrets gives header values and the Kafka password shown as
// <redacted> the current value of destination name.
func (s *Server) keepSecrets(name string, d *config.Destination) {
	for _, cur := range s.P.Forward.Configs() {
		if cur.Name == name {
			for k, v := range d.Headers {
				if v == "<redacted>" {
					d.Headers[k] = cur.Headers[k]
				}
			}
			keepKafkaPassword(d.Kafka, cur.Kafka)
		}
	}
}

// testDestination checks the connection to a configured destination,
// step by step.
func (s *Server) testDestination(r *http.Request) (conntest.Report, error) {
	if s.Remote != nil {
		var rep conntest.Report
		ing, err := s.remoteDestination(r, cluster.KindDestinationTest, &rep)
		rep.Ingestor = ing
		return rep, err
	}
	d, ok := s.P.Forward.Config(r.PathValue("name"))
	if !ok {
		return conntest.Report{}, forwarder.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
	defer cancel()
	return conntest.Run(ctx, d), nil
}

func (s *Server) deleteDestination(r *http.Request) (okAnswer, error) {
	return okResult, s.P.Forward.Remove(r.PathValue("name"))
}

func (s *Server) destinationAction(r *http.Request) (okAnswer, error) {
	disabled, err := disableAction(r)
	if err != nil {
		return okAnswer{}, err
	}
	return okResult, s.P.Forward.SetDisabled(r.PathValue("name"), disabled)
}

// disableAction reads the action enable or disable.
func disableAction(r *http.Request) (bool, error) {
	switch r.PathValue("action") {
	case "enable":
		return false, nil
	case "disable":
		return true, nil
	}
	return false, httpError{http.StatusNotFound, "unknown action (enable, disable)"}
}
