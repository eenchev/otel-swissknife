package ingest

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/wire"
)

// The field numbers of api/ingress/v1/event.proto.
const (
	fVersion       = 1
	fID            = 2
	fTenant        = 3
	fIngestor      = 4
	fBoot          = 5
	fRequestID     = 6
	fReceived      = 7
	fSignal        = 8
	fProtocol      = 9
	fTransport     = 10
	fEncoding      = 11
	fReceiver      = 12
	fRaw           = 13
	fCanonical     = 14
	fItems         = 15
	fPeer          = 16
	fUserAgent     = 17
	fHeaders       = 18
	fNoCapture     = 19
	fSelfTelemetry = 20
	fKafka         = 21
	fArrow         = 22
	fRawOmitted    = 23
	fRawRef        = 24
	fCanonicalRef  = 25
	fDelivery      = 26
)

// ErrVersion means the event has another major version.
var ErrVersion = errors.New("unsupported ingress event version")

// Marshal encodes the event.
func (e *Event) Marshal() []byte {
	same := e.rawIsCanonical()
	b := make([]byte, 0, e.room(same))
	b = wire.PutVarint(b, fVersion, uint64(e.Version))
	b = wire.PutString(b, fID, e.ID)
	b = wire.PutString(b, fTenant, e.Tenant)
	b = wire.PutString(b, fIngestor, e.Ingestor)
	b = wire.PutString(b, fBoot, e.Boot)
	b = wire.PutString(b, fRequestID, e.RequestID)
	if !e.Received.IsZero() {
		b = protowire.AppendTag(b, fReceived, protowire.Fixed64Type)
		b = protowire.AppendFixed64(b, uint64(e.Received.UnixNano()))
	}
	b = wire.PutString(b, fSignal, string(e.Signal))
	b = wire.PutString(b, fProtocol, e.Protocol)
	b = wire.PutString(b, fTransport, e.Transport)
	b = wire.PutString(b, fEncoding, e.Encoding)
	b = wire.PutString(b, fReceiver, e.Receiver)
	if r := e.Raw; r != nil {
		b = wire.PutMessage(b, fRaw, r.marshal(same))
	}
	b = wire.PutBytes(b, fCanonical, e.Canonical)
	b = wire.PutVarint(b, fItems, uint64(max(e.Items, 0)))
	b = wire.PutString(b, fPeer, e.Peer)
	b = wire.PutString(b, fUserAgent, e.UserAgent)
	for _, k := range sortedKeys(e.Headers) {
		b = wire.PutMessage(b, fHeaders, wire.PutString(wire.PutString(nil, 1, k), 2, e.Headers[k]))
	}
	b = wire.PutBool(b, fNoCapture, e.NoCapture)
	b = wire.PutBool(b, fSelfTelemetry, e.SelfTelemetry)
	if k := e.Kafka; k != nil {
		b = wire.PutMessage(b, fKafka, k.marshal())
	}
	if a := e.Arrow; a != nil {
		var m []byte
		m = wire.PutString(m, 1, a.StreamID)
		m = wire.PutVarint(m, 2, uint64(a.BatchID)) //nolint:gosec // two's complement, as protobuf int64
		m = wire.PutVarint(m, 3, a.Seq)
		m = wire.PutVarint(m, 4, uint64(max(a.Requests, 0)))
		b = wire.PutMessage(b, fArrow, m)
	}
	b = wire.PutString(b, fRawOmitted, e.RawOmitted)
	b = e.RawRef.put(b, fRawRef)
	b = e.CanonicalRef.put(b, fCanonicalRef)
	for i := range e.Deliveries {
		b = wire.PutMessage(b, fDelivery, marshalDelivery(&e.Deliveries[i]))
	}
	return b
}

// room is the size of the encoding, or a little more: a large event must
// not be copied to grow.
func (e *Event) room(same bool) int {
	n := len(e.Canonical) + 1024
	for k, v := range e.Headers {
		n += len(k) + len(v) + 16
	}
	if e.Raw != nil && !same {
		n += len(e.Raw.Data)
	}
	return n
}

// marshal encodes the payload; with same, its bytes are in the canonical
// data.
func (r *Raw) marshal(same bool) []byte {
	var m []byte
	if !same {
		m = wire.PutBytes(m, 1, r.Data)
	}
	m = wire.PutString(m, 2, r.ContentType)
	m = wire.PutString(m, 3, r.ContentEncoding)
	m = wire.PutBool(m, 4, r.Decoded)
	m = wire.PutString(m, 5, r.Boundary)
	return wire.PutBool(m, 6, same)
}

// rawIsCanonical tells that the source sent OTLP protobuf: the raw payload
// and the canonical data are the same memory, and the event keeps it once.
func (e *Event) rawIsCanonical() bool {
	return e.Raw != nil && len(e.Raw.Data) > 0 && len(e.Raw.Data) == len(e.Canonical) &&
		&e.Raw.Data[0] == &e.Canonical[0]
}

func (r *Ref) put(b []byte, f protowire.Number) []byte {
	if r == nil {
		return b
	}
	var m []byte
	m = wire.PutString(m, 1, r.Store)
	m = wire.PutString(m, 2, r.Key)
	m = wire.PutVarint(m, 3, uint64(max(r.Size, 0)))
	m = wire.PutString(m, 4, r.SHA256)
	return wire.PutMessage(b, f, m)
}

func (r *Ref) field(f wire.Field) error {
	switch f.Num {
	case 1:
		r.Store = string(f.B)
	case 2:
		r.Key = string(f.B)
	case 3:
		r.Size = int64(f.V) //nolint:gosec // a size
	case 4:
		r.SHA256 = string(f.B)
	default:
	}
	return nil
}

func (k *KafkaSource) marshal() []byte {
	var m []byte
	m = wire.PutString(m, 1, k.Topic)
	m = wire.PutVarint(m, 2, uint64(k.Partition)) //nolint:gosec // two's complement, as protobuf int32
	m = wire.PutVarint(m, 3, uint64(k.Offset))    //nolint:gosec // two's complement, as protobuf int64
	m = wire.PutBytes(m, 4, k.Key)
	for _, h := range k.Headers {
		m = wire.PutMessage(m, 5, wire.PutBytes(wire.PutString(nil, 1, h.Key), 2, h.Value))
	}
	if !k.Timestamp.IsZero() {
		m = protowire.AppendTag(m, 6, protowire.Fixed64Type)
		m = protowire.AppendFixed64(m, uint64(k.Timestamp.UnixNano()))
	}
	m = wire.PutString(m, 7, k.Group)
	return wire.PutString(m, 8, k.Cluster)
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Unmarshal decodes an event. The byte fields share the memory of b.
func Unmarshal(b []byte) (*Event, error) {
	e := &Event{}
	if err := wire.Fields(b, e.field); err != nil {
		return nil, fmt.Errorf("ingress event: %w", err)
	}
	if e.Raw != nil && e.Raw.isOTLP {
		e.Raw.Data, e.Raw.isOTLP = e.Canonical, false
	}
	if e.Version != Version {
		return e, fmt.Errorf("%w %d (this reader: %d)", ErrVersion, e.Version, Version)
	}
	return e, nil
}

// strFields maps the string fields of an event.
func (e *Event) str(n protowire.Number) *string {
	switch n {
	case fID:
		return &e.ID
	case fTenant:
		return &e.Tenant
	case fIngestor:
		return &e.Ingestor
	case fBoot:
		return &e.Boot
	case fRequestID:
		return &e.RequestID
	case fProtocol:
		return &e.Protocol
	case fTransport:
		return &e.Transport
	case fEncoding:
		return &e.Encoding
	case fReceiver:
		return &e.Receiver
	case fPeer:
		return &e.Peer
	case fUserAgent:
		return &e.UserAgent
	case fRawOmitted:
		return &e.RawOmitted
	default:
		return nil
	}
}

func (e *Event) field(f wire.Field) error {
	if s := e.str(f.Num); s != nil {
		*s = string(f.B)
		return nil
	}
	if fn := e.sub(f.Num); fn != nil {
		return wire.Fields(f.B, fn)
	}
	switch f.Num {
	case fDelivery:
		d, err := readDelivery(f.B)
		e.Deliveries = append(e.Deliveries, d)
		return err
	case fVersion:
		e.Version = uint32(f.V) //nolint:gosec // a small number
	case fReceived:
		e.Received = time.Unix(0, int64(f.V)) //nolint:gosec // bit copy
	case fSignal:
		e.Signal = model.Signal(f.B)
	case fCanonical:
		e.Canonical = f.B
	case fItems:
		e.Items = int(f.V) //nolint:gosec // a count
	case fHeaders:
		return e.header(f.B)
	case fNoCapture:
		e.NoCapture = f.V != 0
	case fSelfTelemetry:
		e.SelfTelemetry = f.V != 0
	default:
	}
	return nil
}

// sub returns the reader of a message field of an event, or nil.
func (e *Event) sub(n protowire.Number) func(wire.Field) error {
	switch n {
	case fRaw:
		e.Raw = &Raw{}
		return e.Raw.field
	case fKafka:
		e.Kafka = &KafkaSource{}
		return e.Kafka.field
	case fArrow:
		e.Arrow = &ArrowSource{}
		return e.Arrow.field
	case fRawRef:
		e.RawRef = &Ref{}
		return e.RawRef.field
	case fCanonicalRef:
		e.CanonicalRef = &Ref{}
		return e.CanonicalRef.field
	default:
		return nil
	}
}

// header reads one header of an event.
func (e *Event) header(b []byte) error {
	k, v, err := pair(b)
	if e.Headers == nil {
		e.Headers = map[string]string{}
	}
	e.Headers[string(k)] = string(v)
	return err
}

// pair reads a key (field 1) and a value (field 2).
func pair(b []byte) (key, value []byte, err error) {
	err = wire.Fields(b, func(f wire.Field) error {
		switch f.Num {
		case 1:
			key = f.B
		case 2:
			value = f.B
		default:
		}
		return nil
	})
	return key, value, err
}

func (r *Raw) field(f wire.Field) error {
	switch f.Num {
	case 1:
		r.Data = f.B
	case 2:
		r.ContentType = string(f.B)
	case 3:
		r.ContentEncoding = string(f.B)
	case 4:
		r.Decoded = f.V != 0
	case 5:
		r.Boundary = string(f.B)
	case 6:
		r.isOTLP = f.V != 0
	default:
	}
	return nil
}

func (k *KafkaSource) field(f wire.Field) error {
	switch f.Num {
	case 1:
		k.Topic = string(f.B)
	case 2:
		k.Partition = int32(f.V) //nolint:gosec // two's complement
	case 3:
		k.Offset = int64(f.V) //nolint:gosec // two's complement
	case 4:
		k.Key = f.B
	case 5:
		key, v, err := pair(f.B)
		k.Headers = append(k.Headers, Header{Key: string(key), Value: v})
		return err
	case 6:
		k.Timestamp = time.Unix(0, int64(f.V)) //nolint:gosec // bit copy
	case 7:
		k.Group = string(f.B)
	case 8:
		k.Cluster = string(f.B)
	default:
	}
	return nil
}

func (a *ArrowSource) field(f wire.Field) error {
	switch f.Num {
	case 1:
		a.StreamID = string(f.B)
	case 2:
		a.BatchID = int64(f.V) //nolint:gosec // two's complement
	case 3:
		a.Seq = f.V
	case 4:
		a.Requests = int(f.V) //nolint:gosec // a count
	default:
	}
	return nil
}
