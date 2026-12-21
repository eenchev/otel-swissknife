package api

import (
	"fmt"
	"net/http"
	"reflect"
	"slices"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/receiver"
)

func (s *Server) receiverRoutes(h route) {
	h("GET /api/v1/receivers", do("List the receivers", s.listReceivers).withQuery("instance"))
	h("PUT /api/v1/receivers/{kind}", withBody[config.Listener](
		do("Change a receiver, not its address (Kafka: a config.KafkaReceiver body)",
			onIngestors(s, autosaved(s, s.updateReceiver)))))
	h("POST /api/v1/receivers/{kind}/{action}",
		do("Enable or disable a receiver (action: enable, disable)", onIngestors(s, autosaved(s, s.receiverAction))))
	h("GET /api/v1/settings", do("Get the answer mode", s.settings).withQuery("instance"))
	h("PUT /api/v1/settings", withBody[settingsBody](
		do("Set the answer mode", orDesired(s, s.mainSettings, autosaved(s, s.updateSettings)))))
}

func (s *Server) receiverList() receiversAnswer {
	return receiversAnswer{Receivers: s.Receivers.Status()}
}

func (s *Server) listReceivers(r *http.Request) (receiversAnswer, error) {
	if a, ok, err := fromIngestor[receiversAnswer](s, r, partReceivers); ok {
		return a, err
	}
	return s.receiverList(), nil
}

// receiverAction enables or disables a receiver of the config file. The
// addresses come only from the config file.
func (s *Server) receiverAction(r *http.Request) (receiversAnswer, error) {
	kind := r.PathValue("kind")
	var disabled bool
	switch r.PathValue("action") {
	case "enable":
	case "disable":
		disabled = true
	default:
		return receiversAnswer{}, httpError{http.StatusNotFound, "unknown action (enable, disable)"}
	}
	if kind == receiver.Kafka {
		k := s.Receivers.KafkaConfig()
		if k == nil {
			return receiversAnswer{}, httpError{http.StatusNotFound, "the config file has no Kafka receiver"}
		}
		k.Disabled = disabled
		if err := s.Receivers.ApplyKafka(k); err != nil {
			return receiversAnswer{}, badRequest(err)
		}
		return s.receiverList(), nil
	}
	if !slices.Contains(receiver.Kinds, kind) {
		return receiversAnswer{}, httpError{http.StatusNotFound, fmt.Sprintf("receiver must be one of %v", receiver.Kinds)}
	}
	l := s.Receivers.Config(kind)
	l.Disabled = disabled
	if err := s.Receivers.Apply(kind, l); err != nil {
		return receiversAnswer{}, badRequest(err)
	}
	return s.receiverList(), nil
}

// updateReceiver changes the settings of a receiver of the config file,
// except its address (and for Kafka the brokers, TLS and SASL), which come
// from the config file.
func (s *Server) updateReceiver(r *http.Request) (receiversAnswer, error) {
	kind := r.PathValue("kind")
	if kind == receiver.Kafka {
		return s.updateKafkaReceiver(r)
	}
	if !slices.Contains(receiver.Kinds, kind) {
		return receiversAnswer{}, httpError{http.StatusNotFound, fmt.Sprintf("receiver must be one of %v", receiver.Kinds)}
	}
	var l config.Listener
	if err := decode(r, &l); err != nil {
		return receiversAnswer{}, err
	}
	cur := s.Receivers.Config(kind)
	// A body without the address keeps it: the address cannot change.
	if l.Listen == "" {
		l.Listen = cur.Listen
	}
	if l.Listen != cur.Listen {
		return receiversAnswer{}, errLocked
	}
	// TLS and tokens are identity: they come from the config file only.
	l.TLS, l.Tokens = cur.TLS, cur.Tokens
	if err := (&config.Config{Receivers: receiversWith(kind, l)}).Validate(); err != nil {
		return receiversAnswer{}, badRequest(err)
	}
	if err := s.Receivers.Apply(kind, l); err != nil {
		return receiversAnswer{}, badRequest(err)
	}
	return s.receiverList(), nil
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
func (s *Server) updateKafkaReceiver(r *http.Request) (receiversAnswer, error) {
	cur := s.Receivers.KafkaConfig()
	if cur == nil {
		return receiversAnswer{}, httpError{http.StatusNotFound, "the config file has no Kafka receiver"}
	}
	var k config.KafkaReceiver
	if err := decode(r, &k); err != nil {
		return receiversAnswer{}, err
	}
	keepKafkaPassword(&k.Kafka, &cur.Kafka)
	if err := (&config.Config{Receivers: config.Receivers{Kafka: &k}}).Validate(); err != nil {
		return receiversAnswer{}, badRequest(err)
	}
	if !reflect.DeepEqual(kafkaIdentity(&k.Kafka), kafkaIdentity(&cur.Kafka)) {
		return receiversAnswer{}, errLocked
	}
	if err := s.Receivers.ApplyKafka(&k); err != nil {
		return receiversAnswer{}, badRequest(err)
	}
	return s.receiverList(), nil
}

// keepKafkaPassword keeps the current SASL password when the UI sends it
// back as <redacted>.
func keepKafkaPassword(k, cur *config.Kafka) {
	if k != nil && k.SASL != nil && k.SASL.Password == "<redacted>" && cur != nil && cur.SASL != nil {
		k.SASL.Password = cur.SASL.Password
	}
}
