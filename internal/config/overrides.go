package config

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// ReceiverTuning changes a receiver of the deployment config: the fields
// that the standalone API can change. Its address, TLS, tokens and
// brokers stay locked.
type ReceiverTuning struct {
	Disabled *Disabled `json:"enabled,omitempty"`
	// MaxRequestSize, MaxStreams (Arrow) and CORS (OTLP/HTTP; without
	// origins it is off) are for the listeners.
	MaxRequestSize *ByteSize `json:"max_request_size,omitempty"`
	MaxStreams     *int      `json:"max_streams,omitempty"`
	CORS           *CORS     `json:"cors,omitempty"`
	// The Kafka receiver.
	Topics        *KafkaTopics `json:"topics,omitempty"`
	Encoding      *string      `json:"encoding,omitempty"`
	GroupID       *string      `json:"group_id,omitempty"`
	InitialOffset *string      `json:"initial_offset,omitempty"`
}

// DestinationTuning changes a destination of the deployment config: the
// fields that the standalone API can change. Its type, endpoint, headers,
// TLS, load-balancing backends and brokers stay locked.
type DestinationTuning struct {
	Disabled       *Disabled       `json:"enabled,omitempty"`
	Signals        *[]model.Signal `json:"signals,omitempty"`
	Primary        *bool           `json:"primary,omitempty"`
	ForwardHeaders *[]string       `json:"forward_headers,omitempty"`
	Timeout        *Duration       `json:"timeout,omitempty"`
	Compression    *string         `json:"compression,omitempty"`
	Retry          *Retry          `json:"retry,omitempty"`
	Queue          *Queue          `json:"queue,omitempty"`
	Batch          *Batch          `json:"batch,omitempty"`
	Faults         *Faults         `json:"faults,omitempty"`
	// Routing and DNSInterval are for a load-balancing destination.
	Routing     *string   `json:"routing,omitempty"`
	DNSInterval *Duration `json:"dns_interval,omitempty"`
	// Topics and Encoding are for a Kafka destination.
	Topics   *KafkaTopics `json:"topics,omitempty"`
	Encoding *string      `json:"encoding,omitempty"`
}

// disruptive tells whether the tuning can stop traffic or change where
// data and credentials go.
func (t DestinationTuning) disruptive() bool {
	return t.Disabled != nil || t.Signals != nil || t.Primary != nil || t.ForwardHeaders != nil ||
		t.Faults != nil || t.Topics != nil
}

func set[T any](dst, v *T) {
	if v != nil {
		*dst = *v
	}
}

// changed is a pointer to want when it is not cur, else old: the override
// that is there already stays.
func changed[T any](old *T, cur, want T) *T {
	if reflect.DeepEqual(cur, want) {
		return old
	}
	return &want
}

// applyOverrides applies the overrides of one ingestor. A name that the
// deployment config does not have is an error, except for a new black
// hole.
func applyOverrides(c *Config, s DesiredSettings) error {
	for _, kind := range slices.Sorted(maps.Keys(s.Receivers)) {
		if err := s.Receivers[kind].applyTo(c, kind); err != nil {
			return err
		}
	}
	find := func(name string) int {
		return slices.IndexFunc(c.Destinations, func(d Destination) bool { return d.Name == name })
	}
	primary := ""
	tune := func(name string, t DestinationTuning) error {
		if t.Primary != nil && *t.Primary {
			if primary != "" {
				return fmt.Errorf("destinations: %q and %q are both primary", primary, name)
			}
			primary = name
		}
		return t.applyTo(&c.Destinations[find(name)])
	}
	for _, name := range slices.Sorted(maps.Keys(s.Destinations)) {
		if find(name) < 0 {
			return fmt.Errorf("destinations: %q is not a destination of the ingestor config", name)
		}
		if err := tune(name, s.Destinations[name]); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Blackholes)) {
		if find(name) >= 0 {
			return fmt.Errorf("blackholes: the ingestor config has a destination %q", name)
		}
		c.Destinations = append(c.Destinations, Destination{Name: name, Type: TypeBlackhole, AddedByMain: true})
		if err := tune(name, s.Blackholes[name]); err != nil {
			return err
		}
	}
	// The new primary replaces the one of the deployment config.
	for i := range c.Destinations {
		if d := &c.Destinations[i]; primary != "" && d.Name != primary {
			d.Primary = false
		}
	}
	return nil
}

func (t ReceiverTuning) applyTo(c *Config, kind string) error {
	if kind == TypeKafka && c.Receivers.Kafka != nil {
		return t.ApplyKafka(c.Receivers.Kafka)
	}
	l, ok := c.Receivers.Listeners()[kind]
	if !ok || l.Listen == "" {
		return fmt.Errorf("receivers: %q is not a receiver of the ingestor config", kind)
	}
	return t.ApplyListener(l)
}

// ApplyListener changes a listener.
func (t ReceiverTuning) ApplyListener(l *Listener) error {
	if t.Topics != nil || t.Encoding != nil || t.GroupID != nil || t.InitialOffset != nil {
		return fmt.Errorf("receivers: topics, encoding, group_id and initial_offset are only for the %s receiver", TypeKafka)
	}
	set(&l.Disabled, t.Disabled)
	set(&l.MaxRequestSize, t.MaxRequestSize)
	set(&l.MaxStreams, t.MaxStreams)
	if t.CORS != nil {
		l.CORS = nil
		if len(t.CORS.AllowedOrigins) > 0 {
			v := *t.CORS
			l.CORS = &v
		}
	}
	return nil
}

// ApplyKafka changes the Kafka receiver.
func (t ReceiverTuning) ApplyKafka(k *KafkaReceiver) error {
	if t.MaxRequestSize != nil || t.MaxStreams != nil || t.CORS != nil {
		return fmt.Errorf("receivers: the %s receiver has no max_request_size, max_streams or cors", TypeKafka)
	}
	set(&k.Disabled, t.Disabled)
	set(&k.Topics, t.Topics)
	set(&k.Encoding, t.Encoding)
	set(&k.GroupID, t.GroupID)
	set(&k.InitialOffset, t.InitialOffset)
	return nil
}

// ListenerChange adds the difference of two configs of a listener.
func (t ReceiverTuning) ListenerChange(cur, want Listener) ReceiverTuning {
	t.Disabled = changed(t.Disabled, cur.Disabled, want.Disabled)
	t.MaxRequestSize = changed(t.MaxRequestSize, cur.MaxRequestSize, want.MaxRequestSize)
	t.MaxStreams = changed(t.MaxStreams, cur.MaxStreams, want.MaxStreams)
	t.CORS = changed(t.CORS, *cmp.Or(cur.CORS, &CORS{}), *cmp.Or(want.CORS, &CORS{}))
	return t
}

// KafkaChange adds the difference of two configs of the Kafka receiver.
func (t ReceiverTuning) KafkaChange(cur, want KafkaReceiver) ReceiverTuning {
	t.Disabled = changed(t.Disabled, cur.Disabled, want.Disabled)
	t.Topics = changed(t.Topics, cur.Topics, want.Topics)
	t.Encoding = changed(t.Encoding, cur.Encoding, want.Encoding)
	t.GroupID = changed(t.GroupID, cur.GroupID, want.GroupID)
	t.InitialOffset = changed(t.InitialOffset, cur.InitialOffset, want.InitialOffset)
	return t
}

func (t DestinationTuning) applyTo(d *Destination) error {
	if d.LoadBalance == nil && (t.Routing != nil || t.DNSInterval != nil) {
		return fmt.Errorf("destination %q has no load balancing", d.Name)
	}
	if d.Kafka == nil && (t.Topics != nil || t.Encoding != nil) {
		return fmt.Errorf("destination %q is not a Kafka destination", d.Name)
	}
	set(&d.Disabled, t.Disabled)
	set(&d.Signals, t.Signals)
	set(&d.Primary, t.Primary)
	set(&d.ForwardHeaders, t.ForwardHeaders)
	set(&d.Timeout, t.Timeout)
	set(&d.Compression, t.Compression)
	set(&d.Retry, t.Retry)
	set(&d.Queue, t.Queue)
	if t.Batch != nil {
		b := *t.Batch
		d.Batch = &b
	}
	if t.Faults != nil {
		f := *t.Faults
		d.Faults = &f
	}
	if d.LoadBalance != nil {
		lb := *d.LoadBalance
		set(&lb.Routing, t.Routing)
		set(&lb.DNSInterval, t.DNSInterval)
		d.LoadBalance = &lb
	}
	if d.Kafka != nil {
		k := *d.Kafka
		set(&k.Topics, t.Topics)
		set(&k.Encoding, t.Encoding)
		d.Kafka = &k
	}
	return nil
}

// Apply returns d with the tuning, validated.
func (t DestinationTuning) Apply(d Destination) (Destination, error) {
	err := t.applyTo(&d)
	if err == nil {
		err = d.Normalize()
	}
	return d, err
}

// Change adds the difference of two normalized configs of a destination.
func (t DestinationTuning) Change(cur, want Destination) DestinationTuning {
	t.Disabled = changed(t.Disabled, cur.Disabled, want.Disabled)
	t.Signals = changed(t.Signals, cur.Signals, want.Signals)
	t.Primary = changed(t.Primary, cur.Primary, want.Primary)
	if len(cur.ForwardHeaders)+len(want.ForwardHeaders) > 0 { // nil and empty are the same
		t.ForwardHeaders = changed(t.ForwardHeaders, cur.ForwardHeaders, want.ForwardHeaders)
	}
	t.Timeout = changed(t.Timeout, cur.Timeout, want.Timeout)
	t.Compression = changed(t.Compression, cmp.Or(cur.Compression, "none"), cmp.Or(want.Compression, "none"))
	t.Retry = changed(t.Retry, cur.Retry, want.Retry)
	t.Queue = changed(t.Queue, cur.Queue, want.Queue)
	t.Batch = changed(t.Batch, *cmp.Or(cur.Batch, &Batch{Disabled: true}), *cmp.Or(want.Batch, &Batch{Disabled: true}))
	t.Faults = changed(t.Faults, *cmp.Or(cur.Faults, &Faults{}), *cmp.Or(want.Faults, &Faults{}))
	if cur.LoadBalance != nil && want.LoadBalance != nil {
		t.Routing = changed(t.Routing, cur.LoadBalance.Routing, want.LoadBalance.Routing)
		t.DNSInterval = changed(t.DNSInterval, cur.LoadBalance.DNSInterval, want.LoadBalance.DNSInterval)
	}
	if cur.Kafka != nil && want.Kafka != nil {
		t.Topics = changed(t.Topics, cur.Kafka.Topics, want.Kafka.Topics)
		t.Encoding = changed(t.Encoding, cur.Kafka.Encoding, want.Kafka.Encoding)
	}
	return t
}

// CheckTuning validates the tuning of one destination as far as it can
// without the destination: Main checks it before it publishes.
func CheckTuning(name string, t DestinationTuning) error {
	d := Destination{Name: name, Type: TypeBlackhole}
	if t.Routing != nil || t.DNSInterval != nil {
		d.LoadBalance = &LoadBalance{}
	}
	if t.Topics != nil || t.Encoding != nil {
		d.Kafka = &Kafka{}
	}
	if err := t.applyTo(&d); err != nil {
		return err
	}
	return d.Normalize()
}
