package capture

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/wire"
)

// The fields of a stored item, a protobuf message. The seq and the capture
// time are in the store (storage.Item). An item has either fDelivery (an
// update) or the other fields.
const (
	fDelivery = iota + 1
	fSignal
	fService
	fName
	fType
	fError
	fTraceID
	fExemplarTraceID
	fEventID
	fSampleRatio
	fRequest // JSON
	fOTLP    // an export request with one item
)

// Encode is the record as the stores keep it. It has no readable content:
// the reader makes that from the OTLP data.
func (r *Record) Encode() ([]byte, error) { return r.encode(&lastRequest{}) }

// lastRequest keeps the JSON of the last request that a save encoded: the
// items of a request come one after the other.
type lastRequest struct {
	req  *flow.Request
	json []byte
}

func (l *lastRequest) of(r *Record) ([]byte, error) {
	if r.Request != nil && r.Request == l.req {
		return l.json, nil
	}
	v := r.request()
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err == nil && r.Request != nil {
		l.req, l.json = r.Request, b
	}
	return b, err
}

func (r *Record) encode(l *lastRequest) ([]byte, error) {
	req, err := l.of(r)
	if err != nil {
		return nil, err
	}
	otlp, err := r.otlp()
	if err != nil {
		return nil, err
	}
	b := make([]byte, 0, len(otlp)+len(req)+len(r.Service)+len(r.Name)+len(r.TraceID)+len(r.EventID)+96)
	b = wire.PutString(b, fSignal, string(r.Signal))
	b = wire.PutString(b, fService, r.Service)
	b = wire.PutString(b, fName, r.Name)
	b = wire.PutString(b, fType, r.Type)
	b = wire.PutBool(b, fError, r.Error)
	b = wire.PutString(b, fTraceID, r.TraceID)
	for _, id := range r.ExemplarTraceIDs {
		b = wire.PutString(b, fExemplarTraceID, id)
	}
	b = wire.PutString(b, fEventID, r.EventID)
	b = wire.PutFixed64(b, fSampleRatio, math.Float64bits(r.SampleRatio))
	b = wire.PutBytes(b, fRequest, req)
	return wire.PutBytes(b, fOTLP, otlp), nil
}

// otlp is the item as an encoded export request.
func (r *Record) otlp() ([]byte, error) {
	if r.body != nil {
		return r.body.otlp, nil
	}
	m, err := r.OTLP()
	if err != nil {
		return nil, err
	}
	return proto.Marshal(m)
}

// decodeRecord reads the result of Encode. The record keeps no memory of b.
func decodeRecord(b []byte) (*Record, error) {
	r := &Record{loaded: &loadedData{}}
	err := wire.Fields(b, r.setField)
	if err == nil && (r.Signal == "" || r.body == nil) {
		err = errors.New("no signal or no OTLP data")
	}
	if err != nil {
		return nil, fmt.Errorf("stored item: %w", err)
	}
	return r, nil
}

func (r *Record) setField(f wire.Field) (err error) {
	switch f.Num {
	case fSignal:
		r.Signal, err = model.ParseSignal(string(f.B))
	case fService:
		r.Service = string(f.B)
	case fName:
		r.Name = string(f.B)
	case fType:
		r.Type = string(f.B)
	case fError:
		r.Error = f.V != 0
	case fTraceID:
		r.TraceID = string(f.B)
	case fExemplarTraceID:
		r.ExemplarTraceIDs = append(r.ExemplarTraceIDs, string(f.B))
	case fEventID:
		r.EventID = string(f.B)
	case fSampleRatio:
		r.SampleRatio = math.Float64frombits(f.V)
	case fRequest:
		r.loaded.request = bytes.Clone(f.B)
	case fOTLP:
		r.body = &body{otlp: bytes.Clone(f.B)}
	default:
	}
	return err
}

// encode is the update as the stores keep it.
func (u *update) encode() ([]byte, error) {
	b, err := json.Marshal(u.Delivery)
	if err != nil {
		return nil, err
	}
	return wire.PutBytes(nil, fDelivery, b), nil
}

// isUpdate tells the stored updates from the items.
func isUpdate(data []byte) bool {
	num, _, n := protowire.ConsumeTag(data)
	return n > 0 && num == fDelivery
}

func decodeUpdate(data []byte) (*flow.Delivery, error) {
	var d *flow.Delivery
	err := wire.Fields(data, func(f wire.Field) error { return json.Unmarshal(f.B, &d) })
	if err == nil && d == nil {
		err = errors.New("stored delivery: no data")
	}
	return d, err
}
