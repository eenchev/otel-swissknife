package api

import (
	"fmt"
	"net/http"
	"reflect"
	"slices"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/receiver"
)

var errReceiverKind = httpError{http.StatusNotFound, fmt.Sprintf("receiver must be one of %v", receiver.Kinds)}

func (s *Server) receiverRoutes(h route) {
	h("GET /api/v1/receivers", do("List the receivers", s.listReceivers).withQuery("instance"))
	h("PUT /api/v1/receivers/{kind}", withBody[config.Listener](
		do("Change a receiver, not its address (Kafka: a config.KafkaReceiver body). On Main: of the ingestor "+
			"in instance", orDesired(s, s.mainUpdateReceiver, autosaved(s, s.updateReceiver))).withQuery("instance")))
	h("POST /api/v1/receivers/{kind}/{action}",
		do("Enable or disable a receiver (action: enable, disable). On Main: of the ingestor in instance",
			orDesired(s, s.mainReceiverAction, autosaved(s, s.receiverAction))).withQuery("instance"))
	h("GET /api/v1/settings", do("Get the answer mode", s.settings).withQuery("instance"))
	h("PUT /api/v1/settings", withBody[settingsBody](
		do("Set the answer mode and the service attributes. On Main: of all ingestors and analyzers",
			orDesired(s, s.mainSettings, autosaved(s, s.updateSettings)))))
}

func (s *Server) listReceivers(r *http.Request) (app.ReceiverList, error) {
	if a, ok, err := fromIngestor[app.ReceiverList](s, r, app.PartReceivers); ok {
		return a, err
	}
	return s.ReceiverList(), nil
}

// receiverAction enables or disables a receiver of the config file. The
// addresses come only from the config file.
func (s *Server) receiverAction(r *http.Request) (app.ReceiverList, error) {
	kind := r.PathValue("kind")
	disabled, err := disableAction(r)
	if err != nil {
		return app.ReceiverList{}, err
	}
	if kind == receiver.Kafka {
		k := s.Receivers.KafkaConfig()
		if k == nil {
			return app.ReceiverList{}, httpError{http.StatusNotFound, "the config file has no Kafka receiver"}
		}
		k.Disabled = config.Disabled(disabled)
		if err := s.Receivers.ApplyKafka(k); err != nil {
			return app.ReceiverList{}, badRequest(err)
		}
		return s.ReceiverList(), nil
	}
	if !slices.Contains(receiver.Kinds, kind) {
		return app.ReceiverList{}, errReceiverKind
	}
	l := s.Receivers.Config(kind)
	l.Disabled = config.Disabled(disabled)
	if err := s.Receivers.Apply(kind, l); err != nil {
		return app.ReceiverList{}, badRequest(err)
	}
	return s.ReceiverList(), nil
}

// updateReceiver changes the settings of a receiver of the config file,
// except its address (and for Kafka the brokers, TLS and SASL), which come
// from the config file.
func (s *Server) updateReceiver(r *http.Request) (app.ReceiverList, error) {
	kind := r.PathValue("kind")
	if kind == receiver.Kafka {
		return s.updateKafkaReceiver(r)
	}
	if !slices.Contains(receiver.Kinds, kind) {
		return app.ReceiverList{}, errReceiverKind
	}
	l, err := listenerBody(r, kind, s.Receivers.Config(kind))
	if err != nil {
		return app.ReceiverList{}, err
	}
	if err := s.Receivers.Apply(kind, l); err != nil {
		return app.ReceiverList{}, badRequest(err)
	}
	return s.ReceiverList(), nil
}

// listenerBody reads the wanted config of the listener cur, validated.
func listenerBody(r *http.Request, kind string, cur config.Listener) (config.Listener, error) {
	var l config.Listener
	if err := decode(r, &l); err != nil {
		return l, err
	}
	// A body without the address keeps it: the address cannot change.
	if l.Listen == "" {
		l.Listen = cur.Listen
	}
	if l.Listen != cur.Listen {
		return l, errLocked
	}
	// TLS and tokens are identity: they come from the config file only.
	l.TLS, l.Tokens = cur.TLS, cur.Tokens
	c := &config.Config{Receivers: receiversWith(kind, l)}
	if err := c.Validate(); err != nil {
		return l, badRequest(err)
	}
	return *c.Receivers.Listeners()[kind], nil
}

// receiversWith is a Receivers with only the listener of kind set, to
// validate it.
func receiversWith(kind string, l config.Listener) config.Receivers {
	var r config.Receivers
	*r.Listeners()[kind] = l
	return r
}

// updateKafkaReceiver changes the topics, the encoding and the consumer
// group of the Kafka receiver of the config file. A SASL password shown as
// <redacted> keeps its current value.
func (s *Server) updateKafkaReceiver(r *http.Request) (app.ReceiverList, error) {
	cur := s.Receivers.KafkaConfig()
	if cur == nil {
		return app.ReceiverList{}, httpError{http.StatusNotFound, "the config file has no Kafka receiver"}
	}
	k, err := kafkaBody(r, cur)
	if err != nil {
		return app.ReceiverList{}, err
	}
	if err := s.Receivers.ApplyKafka(&k); err != nil {
		return app.ReceiverList{}, badRequest(err)
	}
	return s.ReceiverList(), nil
}

// kafkaBody reads the wanted config of the Kafka receiver cur, validated.
func kafkaBody(r *http.Request, cur *config.KafkaReceiver) (config.KafkaReceiver, error) {
	var k config.KafkaReceiver
	if err := decode(r, &k); err != nil {
		return k, err
	}
	keepKafkaPassword(&k.Kafka, &cur.Kafka)
	if err := (&config.Config{Receivers: config.Receivers{Kafka: &k}}).Validate(); err != nil {
		return k, badRequest(err)
	}
	if !reflect.DeepEqual(kafkaIdentity(&k.Kafka), kafkaIdentity(&cur.Kafka)) {
		return k, errLocked
	}
	return k, nil
}

// keepKafkaPassword keeps the current SASL password when the UI sends it
// back as <redacted>.
func keepKafkaPassword(k, cur *config.Kafka) {
	if k != nil && k.SASL != nil && k.SASL.Password == "<redacted>" && cur != nil && cur.SASL != nil {
		k.SASL.Password = cur.SASL.Password
	}
}
