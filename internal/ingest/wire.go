package ingest

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/eenchev/otel-swissknife/internal/model"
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
	b = putVarint(b, fVersion, uint64(e.Version))
	b = putString(b, fID, e.ID)
	b = putString(b, fTenant, e.Tenant)
	b = putString(b, fIngestor, e.Ingestor)
	b = putString(b, fBoot, e.Boot)
	b = putString(b, fRequestID, e.RequestID)
	if !e.Received.IsZero() {
		b = protowire.AppendTag(b, fReceived, protowire.Fixed64Type)
		b = protowire.AppendFixed64(b, uint64(e.Received.UnixNano()))
	}
	b = putString(b, fSignal, string(e.Signal))
	b = putString(b, fProtocol, e.Protocol)
	b = putString(b, fTransport, e.Transport)
	b = putString(b, fEncoding, e.Encoding)
	b = putString(b, fReceiver, e.Receiver)
	if r := e.Raw; r != nil {
		b = putMessage(b, fRaw, r.marshal(same))
	}
	b = putBytes(b, fCanonical, e.Canonical)
	b = putVarint(b, fItems, uint64(max(e.Items, 0)))
	b = putString(b, fPeer, e.Peer)
	b = putString(b, fUserAgent, e.UserAgent)
	for _, k := range sortedKeys(e.Headers) {
		b = putMessage(b, fHeaders, putString(putString(nil, 1, k), 2, e.Headers[k]))
	}
	b = putBool(b, fNoCapture, e.NoCapture)
	b = putBool(b, fSelfTelemetry, e.SelfTelemetry)
	if k := e.Kafka; k != nil {
		b = putMessage(b, fKafka, k.marshal())
	}
	if a := e.Arrow; a != nil {
		var m []byte
		m = putString(m, 1, a.StreamID)
		m = putVarint(m, 2, uint64(a.BatchID)) //nolint:gosec // two's complement, as protobuf int64
		m = putVarint(m, 3, a.Seq)
		m = putVarint(m, 4, uint64(max(a.Requests, 0)))
		b = putMessage(b, fArrow, m)
	}
	b = putString(b, fRawOmitted, e.RawOmitted)
	b = e.RawRef.put(b, fRawRef)
	b = e.CanonicalRef.put(b, fCanonicalRef)
	for i := range e.Deliveries {
		b = putMessage(b, fDelivery, marshalDelivery(&e.Deliveries[i]))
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
		m = putBytes(m, 1, r.Data)
	}
	m = putString(m, 2, r.ContentType)
	m = putString(m, 3, r.ContentEncoding)
	m = putBool(m, 4, r.Decoded)
	m = putString(m, 5, r.Boundary)
	return putBool(m, 6, same)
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
	m = putString(m, 1, r.Store)
	m = putString(m, 2, r.Key)
	m = putVarint(m, 3, uint64(max(r.Size, 0)))
	m = putString(m, 4, r.SHA256)
	return putMessage(b, f, m)
}

func (r *Ref) field(f field) error {
	switch f.num {
	case 1:
		r.Store = string(f.b)
	case 2:
		r.Key = string(f.b)
	case 3:
		r.Size = int64(f.v) //nolint:gosec // a size
	case 4:
		r.SHA256 = string(f.b)
	default:
	}
	return nil
}

func (k *KafkaSource) marshal() []byte {
	var m []byte
	m = putString(m, 1, k.Topic)
	m = putVarint(m, 2, uint64(k.Partition)) //nolint:gosec // two's complement, as protobuf int32
	m = putVarint(m, 3, uint64(k.Offset))    //nolint:gosec // two's complement, as protobuf int64
	m = putBytes(m, 4, k.Key)
	for _, h := range k.Headers {
		m = putMessage(m, 5, putBytes(putString(nil, 1, h.Key), 2, h.Value))
	}
	if !k.Timestamp.IsZero() {
		m = protowire.AppendTag(m, 6, protowire.Fixed64Type)
		m = protowire.AppendFixed64(m, uint64(k.Timestamp.UnixNano()))
	}
	m = putString(m, 7, k.Group)
	return putString(m, 8, k.Cluster)
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func putVarint(b []byte, f protowire.Number, v uint64) []byte {
	if v == 0 {
		return b
	}
	return protowire.AppendVarint(protowire.AppendTag(b, f, protowire.VarintType), v)
}

func putBool(b []byte, f protowire.Number, v bool) []byte {
	if !v {
		return b
	}
	return putVarint(b, f, 1)
}

func putString(b []byte, f protowire.Number, s string) []byte {
	if s == "" {
		return b
	}
	return protowire.AppendString(protowire.AppendTag(b, f, protowire.BytesType), s)
}

func putBytes(b []byte, f protowire.Number, v []byte) []byte {
	if len(v) == 0 {
		return b
	}
	return protowire.AppendBytes(protowire.AppendTag(b, f, protowire.BytesType), v)
}

func putMessage(b []byte, f protowire.Number, m []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(b, f, protowire.BytesType), m)
}

// field is one decoded field: a varint, fixed64 or bytes value.
type field struct {
	num protowire.Number
	v   uint64
	b   []byte
}

// fields reads the fields of a message; it skips groups and fixed32.
func fields(b []byte, fn func(field) error) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		f := field{num: num}
		switch typ {
		case protowire.VarintType:
			f.v, n = protowire.ConsumeVarint(b)
		case protowire.Fixed64Type:
			f.v, n = protowire.ConsumeFixed64(b)
		case protowire.BytesType:
			f.b, n = protowire.ConsumeBytes(b)
		default:
			n = protowire.ConsumeFieldValue(num, typ, b)
		}
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		if typ == protowire.VarintType || typ == protowire.Fixed64Type || typ == protowire.BytesType {
			if err := fn(f); err != nil {
				return err
			}
		}
	}
	return nil
}

// Unmarshal decodes an event. The byte fields share the memory of b.
func Unmarshal(b []byte) (*Event, error) {
	e := &Event{}
	if err := fields(b, e.field); err != nil {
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

func (e *Event) field(f field) error {
	if s := e.str(f.num); s != nil {
		*s = string(f.b)
		return nil
	}
	if fn := e.sub(f.num); fn != nil {
		return fields(f.b, fn)
	}
	switch f.num {
	case fDelivery:
		d, err := readDelivery(f.b)
		e.Deliveries = append(e.Deliveries, d)
		return err
	case fVersion:
		e.Version = uint32(f.v) //nolint:gosec // a small number
	case fReceived:
		e.Received = time.Unix(0, int64(f.v)) //nolint:gosec // bit copy
	case fSignal:
		e.Signal = model.Signal(f.b)
	case fCanonical:
		e.Canonical = f.b
	case fItems:
		e.Items = int(f.v) //nolint:gosec // a count
	case fHeaders:
		return e.header(f.b)
	case fNoCapture:
		e.NoCapture = f.v != 0
	case fSelfTelemetry:
		e.SelfTelemetry = f.v != 0
	default:
	}
	return nil
}

// sub returns the reader of a message field of an event, or nil.
func (e *Event) sub(n protowire.Number) func(field) error {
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
	err = fields(b, func(f field) error {
		switch f.num {
		case 1:
			key = f.b
		case 2:
			value = f.b
		default:
		}
		return nil
	})
	return key, value, err
}

func (r *Raw) field(f field) error {
	switch f.num {
	case 1:
		r.Data = f.b
	case 2:
		r.ContentType = string(f.b)
	case 3:
		r.ContentEncoding = string(f.b)
	case 4:
		r.Decoded = f.v != 0
	case 5:
		r.Boundary = string(f.b)
	case 6:
		r.isOTLP = f.v != 0
	default:
	}
	return nil
}

func (k *KafkaSource) field(f field) error {
	switch f.num {
	case 1:
		k.Topic = string(f.b)
	case 2:
		k.Partition = int32(f.v) //nolint:gosec // two's complement
	case 3:
		k.Offset = int64(f.v) //nolint:gosec // two's complement
	case 4:
		k.Key = f.b
	case 5:
		key, v, err := pair(f.b)
		k.Headers = append(k.Headers, Header{Key: string(key), Value: v})
		return err
	case 6:
		k.Timestamp = time.Unix(0, int64(f.v)) //nolint:gosec // bit copy
	case 7:
		k.Group = string(f.b)
	case 8:
		k.Cluster = string(f.b)
	default:
	}
	return nil
}

func (a *ArrowSource) field(f field) error {
	switch f.num {
	case 1:
		a.StreamID = string(f.b)
	case 2:
		a.BatchID = int64(f.v) //nolint:gosec // two's complement
	case 3:
		a.Seq = f.v
	case 4:
		a.Requests = int(f.v) //nolint:gosec // a count
	default:
	}
	return nil
}
