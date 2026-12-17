package arrow

import (
	"bytes"
	"fmt"
	"strings"

	arrowpb "github.com/open-telemetry/otel-arrow/go/api/experimental/arrow/v1"
	"github.com/open-telemetry/otel-arrow/go/pkg/otel/arrow_record"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"golang.org/x/net/http2/hpack"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Signals are the signals of OTel Arrow: it has no profiles.
var Signals = model.StableSignals

// toArrow encodes one OTLP export request (protobuf) as an Arrow batch.
// The producer keeps the dictionaries of its stream.
func toArrow(p *arrow_record.Producer, sig model.Signal, otlp []byte) (bar *arrowpb.BatchArrowRecords, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = panicErr(r)
		}
	}()
	switch sig {
	case model.Traces:
		td, err := (&ptrace.ProtoUnmarshaler{}).UnmarshalTraces(otlp)
		if err != nil {
			return nil, err
		}
		return p.BatchArrowRecordsFromTraces(td)
	case model.Metrics:
		md, err := (&pmetric.ProtoUnmarshaler{}).UnmarshalMetrics(otlp)
		if err != nil {
			return nil, err
		}
		return p.BatchArrowRecordsFromMetrics(md)
	case model.Logs:
		ld, err := (&plog.ProtoUnmarshaler{}).UnmarshalLogs(otlp)
		if err != nil {
			return nil, err
		}
		return p.BatchArrowRecordsFromLogs(ld)
	case model.Profiles: // OTel Arrow has no profiles
	}
	return nil, fmt.Errorf("unknown signal %q", sig)
}

// fromArrow decodes an Arrow batch into OTLP export requests (protobuf).
// The consumer keeps the dictionaries of its stream. A bad batch from a
// client can make the Arrow library panic: that is an error, not a crash.
func fromArrow(c *arrow_record.Consumer, sig model.Signal, bar *arrowpb.BatchArrowRecords) (out [][]byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = panicErr(r)
		}
	}()
	if err := checkBatch(bar); err != nil {
		return nil, err
	}
	switch sig {
	case model.Traces:
		tds, err := c.TracesFrom(bar)
		return marshalAll(tds, err, (&ptrace.ProtoMarshaler{}).MarshalTraces)
	case model.Metrics:
		mds, err := c.MetricsFrom(bar)
		return marshalAll(mds, err, (&pmetric.ProtoMarshaler{}).MarshalMetrics)
	case model.Logs:
		lds, err := c.LogsFrom(bar)
		return marshalAll(lds, err, (&plog.ProtoMarshaler{}).MarshalLogs)
	case model.Profiles: // OTel Arrow has no profiles
	}
	return nil, fmt.Errorf("unknown signal %q", sig)
}

// panicErr is the error for a panic of the Arrow library.
func panicErr(r any) error { return fmt.Errorf("bad Arrow data: %v", r) }

func marshalAll[T any](items []T, err error, marshal func(T) ([]byte, error)) ([][]byte, error) {
	if err != nil {
		return nil, err
	}
	out := make([][]byte, 0, len(items))
	for _, it := range items {
		b, err := marshal(it)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

// headerEncoder writes the headers of a batch with HPACK, as OTel Arrow
// does. The HPACK table belongs to one stream.
type headerEncoder struct {
	buf bytes.Buffer
	enc *hpack.Encoder
}

func newHeaderEncoder() *headerEncoder {
	e := &headerEncoder{}
	e.enc = hpack.NewEncoder(&e.buf)
	return e
}

func (e *headerEncoder) encode(h map[string][]string) ([]byte, error) {
	if len(h) == 0 {
		return nil, nil
	}
	e.buf.Reset()
	for k, vs := range h {
		for _, v := range vs {
			if err := e.enc.WriteField(hpack.HeaderField{Name: k, Value: v}); err != nil {
				return nil, err
			}
		}
	}
	return bytes.Clone(e.buf.Bytes()), nil
}

// decodeHeaders reads the HPACK headers of a batch (lower-case keys).
func decodeHeaders(d *hpack.Decoder, raw []byte) (map[string][]string, error) {
	h := map[string][]string{}
	if len(raw) == 0 {
		return h, nil
	}
	fields, err := d.DecodeFull(raw)
	if err != nil {
		return nil, fmt.Errorf("batch headers: %w", err)
	}
	for _, f := range fields {
		k := strings.ToLower(f.Name)
		h[k] = append(h[k], f.Value)
	}
	return h, nil
}
