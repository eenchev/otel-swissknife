package api

import (
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/receiver"
)

// On Main, a change of a receiver or a destination publishes a new version
// of the overrides of one ingestor, as PUT
// /api/v1/cluster/settings/{instance} does: the same editors, checks and
// audit (docs/cluster.md#pipeline-on-main). The answer has the wanted
// config; the ingestor applies it in one status interval.

// target is the ingestor that a change on Main is for: instance, which
// can be left out only when one ingestor runs.
func (s *Server) target(r *http.Request) (string, error) {
	if id := r.URL.Query().Get("instance"); id != "" {
		return id, nil
	}
	lives, err := s.Live.Get(r.Context(), time.Now())
	if err != nil {
		return "", err
	}
	id := ""
	for i := range lives {
		if lives[i].Pipeline == nil {
			continue
		}
		if id != "" {
			return "", httpError{http.StatusBadRequest, "choose the ingestor to change in instance"}
		}
		id = lives[i].Instance
	}
	if id == "" {
		return "", httpError{http.StatusNotFound, "no running ingestor shows its pipeline"}
	}
	return id, nil
}

// publishOverrides changes the overrides of the ingestor id with change
// and publishes the next version.
func (s *Server) publishOverrides(r *http.Request, id string, change func(*config.DesiredSettings) error) error {
	return s.publishTo(r, s.ingestorSettings(), id, change)
}

// publishTo is publishOverrides for the instances of a role.
func (s *Server) publishTo(r *http.Request, set settingsSet, id string,
	change func(*config.DesiredSettings) error,
) error {
	if set.d == nil {
		return errNoSettings
	}
	cur, _, err := set.d.Read(r.Context(), id)
	if err != nil {
		return badRequest(err)
	}
	b := desiredBody{Version: cur.Version, Settings: cur.Settings}
	if err := change(&b.Settings); err != nil {
		return err
	}
	_, err = s.publishInstance(r, set, id, b)
	return err
}

type tuningChange func(cur config.Destination, t config.DestinationTuning) (config.DestinationTuning, error)

// editDestination changes the tuning of the destination in the path, on
// the ingestor of the request.
func (s *Server) editDestination(r *http.Request, change tuningChange) (forwarder.Status, error) {
	id, err := s.target(r)
	if err != nil {
		return forwarder.Status{}, err
	}
	list, err := livePart[app.DestinationList](s, r, id, app.PartDestinations)
	if err != nil {
		return forwarder.Status{}, err
	}
	name := r.PathValue("name")
	var st forwarder.Status
	err = s.publishOverrides(r, id, func(d *config.DesiredSettings) error {
		t, added := d.Blackholes[name]
		if added {
			st = newStatus(config.Destination{Name: name, Type: config.TypeBlackhole})
		} else {
			t = d.Destinations[name]
		}
		i := slices.IndexFunc(list.Destinations, func(d forwarder.Status) bool { return d.Config.Name == name })
		if i >= 0 {
			st = list.Destinations[i]
		}
		// The ingestor can still show a black hole that Main removed. An
		// override for it would make the ingestor refuse all its settings.
		if !added && (i < 0 || st.Config.AddedByMain) {
			return forwarder.ErrNotFound
		}
		// The ingestor did not apply the last version yet, maybe.
		cur, err := t.Apply(st.Config)
		if err != nil {
			return badRequest(err)
		}
		if t, err = change(cur, t); err != nil {
			return err
		}
		if st.Config, err = t.Apply(st.Config); err != nil {
			return badRequest(err)
		}
		s.hideHistograms(&st)
		putTuning(d, added, name, t)
		return nil
	})
	return st, err
}

// newStatus is the status of a destination that no ingestor shows yet.
func newStatus(d config.Destination) forwarder.Status {
	return forwarder.Status{Config: d, QueueCapacity: d.Queue.Size, Health: "idle"}
}

// putTuning sets the tuning of a destination, or of a black hole that Main
// added. A new primary replaces the
// primary of the other overrides.
func putTuning(d *config.DesiredSettings, added bool, name string, t config.DestinationTuning) {
	where := &d.Destinations
	if added {
		where = &d.Blackholes
	}
	if *where == nil {
		*where = map[string]config.DestinationTuning{}
	}
	if t.Primary != nil && *t.Primary {
		for _, m := range []map[string]config.DestinationTuning{d.Destinations, d.Blackholes} {
			for n, o := range m {
				if o.Primary != nil && *o.Primary {
					o.Primary = nil
					m[n] = o
				}
			}
		}
	}
	(*where)[name] = t
}

func (s *Server) mainCreateDestination(r *http.Request) (forwarder.Status, error) {
	var d config.Destination
	if err := decode(r, &d); err != nil {
		return forwarder.Status{}, err
	}
	if d.Type != config.TypeBlackhole {
		return forwarder.Status{}, errLocked
	}
	if err := d.Normalize(); err != nil {
		return forwarder.Status{}, badRequest(err)
	}
	id, err := s.target(r)
	if err != nil {
		return forwarder.Status{}, err
	}
	list, err := livePart[app.DestinationList](s, r, id, app.PartDestinations)
	if err != nil {
		return forwarder.Status{}, err
	}
	empty := config.Destination{Name: d.Name, Type: config.TypeBlackhole}
	if err := empty.Normalize(); err != nil {
		return forwarder.Status{}, badRequest(err)
	}
	err = s.publishOverrides(r, id, func(o *config.DesiredSettings) error {
		_, added := o.Blackholes[d.Name]
		if added || slices.ContainsFunc(list.Destinations, func(x forwarder.Status) bool { return x.Config.Name == d.Name }) {
			return badRequest(fmt.Errorf("destination %q already exists", d.Name))
		}
		putTuning(o, true, d.Name, config.DestinationTuning{}.Change(empty, d))
		return nil
	})
	return newStatus(d), err
}

func (s *Server) mainUpdateDestination(r *http.Request) (forwarder.Status, error) {
	var d config.Destination
	if err := decode(r, &d); err != nil {
		return forwarder.Status{}, err
	}
	d.Name = r.PathValue("name")
	if err := d.Normalize(); err != nil {
		return forwarder.Status{}, badRequest(err)
	}
	return s.editDestination(r, func(
		cur config.Destination, t config.DestinationTuning,
	) (config.DestinationTuning, error) {
		if !mayBecome(cur, d) {
			return t, errLocked
		}
		return t.Change(cur, d), nil
	})
}

func (s *Server) mainDestinationAction(r *http.Request) (okAnswer, error) {
	disabled, err := disableAction(r)
	if err != nil {
		return okAnswer{}, err
	}
	_, err = s.editDestination(r, func(
		_ config.Destination, t config.DestinationTuning,
	) (config.DestinationTuning, error) {
		t.Disabled = new(config.Disabled(disabled))
		return t, nil
	})
	return okResult, err
}

// mainDeleteDestination removes a black hole that Main added. The config
// file of the ingestor owns the other destinations.
func (s *Server) mainDeleteDestination(r *http.Request) (okAnswer, error) {
	id, err := s.target(r)
	if err != nil {
		return okAnswer{}, err
	}
	name := r.PathValue("name")
	return okResult, s.publishOverrides(r, id, func(d *config.DesiredSettings) error {
		if _, ok := d.Blackholes[name]; !ok {
			return httpError{http.StatusBadRequest, fmt.Sprintf("main did not add the destination %q: disable it, "+
				"or remove it from the config of ingestor %s", name, id)}
		}
		delete(d.Blackholes, name)
		return nil
	})
}

// editReceiver changes the tuning of the receiver in the path, on the
// ingestor of the request. It answers with the receivers as they will be.
func (s *Server) editReceiver(r *http.Request,
	change func(cur receiver.Status, t config.ReceiverTuning) (config.ReceiverTuning, error),
) (app.ReceiverList, error) {
	kind := r.PathValue("kind")
	if kind != receiver.Kafka && !slices.Contains(receiver.Kinds, kind) {
		return app.ReceiverList{}, errReceiverKind
	}
	id, err := s.target(r)
	if err != nil {
		return app.ReceiverList{}, err
	}
	list, err := livePart[app.ReceiverList](s, r, id, app.PartReceivers)
	if err != nil {
		return list, err
	}
	i := slices.IndexFunc(list.Receivers, func(x receiver.Status) bool { return x.Kind == kind })
	if i < 0 || (list.Receivers[i].Config.Listen == "" && list.Receivers[i].Kafka == nil) {
		return app.ReceiverList{}, httpError{
			http.StatusNotFound,
			fmt.Sprintf("the config of ingestor %s has no %s receiver", id, kind),
		}
	}
	st := &list.Receivers[i]
	apply := func(t config.ReceiverTuning) error {
		if st.Kafka != nil {
			return t.ApplyKafka(st.Kafka)
		}
		return t.ApplyListener(&st.Config)
	}
	err = s.publishOverrides(r, id, func(d *config.DesiredSettings) error {
		// The ingestor did not apply the last version yet, maybe.
		if err := apply(d.Receivers[kind]); err != nil {
			return badRequest(err)
		}
		t, err := change(*st, d.Receivers[kind])
		if err != nil {
			return err
		}
		if d.Receivers == nil {
			d.Receivers = map[string]config.ReceiverTuning{}
		}
		d.Receivers[kind] = t
		return apply(t)
	})
	return list, err
}

func (s *Server) mainUpdateReceiver(r *http.Request) (app.ReceiverList, error) {
	return s.editReceiver(r, func(cur receiver.Status, t config.ReceiverTuning) (config.ReceiverTuning, error) {
		if cur.Kafka != nil {
			k, err := kafkaBody(r, cur.Kafka)
			return t.KafkaChange(*cur.Kafka, k), err
		}
		l, err := listenerBody(r, cur.Kind, cur.Config)
		return t.ListenerChange(cur.Config, l), err
	})
}

func (s *Server) mainReceiverAction(r *http.Request) (app.ReceiverList, error) {
	disabled, err := disableAction(r)
	if err != nil {
		return app.ReceiverList{}, err
	}
	return s.editReceiver(r, func(_ receiver.Status, t config.ReceiverTuning) (config.ReceiverTuning, error) {
		t.Disabled = new(config.Disabled(disabled))
		return t, nil
	})
}
