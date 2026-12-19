package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/bundle"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
)

// MaxInput is the most bytes read from one input.
const MaxInput = 256 << 20

// FromRecords makes items of captured records.
func FromRecords(recs []*capture.Record, source string) ([]Item, error) {
	var out []Item
	for _, r := range recs {
		msg, err := r.OTLP()
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", r.Seq, err)
		}
		model.Walk(msg, func(v *model.View) {
			out = append(out, Item{View: v, Seq: r.Seq, Source: source})
		})
	}
	return out, nil
}

// Read reads the items of one input: a capture bundle, or OTLP/JSON
// export requests (one JSON object, or one per line as the Collector file
// exporter writes them). Source names the input in violations.
func Read(r io.Reader, source string) ([]Item, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxInput+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxInput {
		return nil, fmt.Errorf("%s: larger than %d MiB", source, MaxInput>>20)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var out []Item
	for n := 1; ; n++ {
		var raw json.RawMessage
		if err := dec.Decode(&raw); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("%s: object %d: %w", source, n, err)
		}
		items, err := readObject(raw, source)
		if err != nil {
			return nil, fmt.Errorf("%s: object %d: %w", source, n, err)
		}
		out = append(out, items...)
	}
	return out, nil
}

// probe has the top-level keys that tell what an object is.
type probe struct {
	Format           string          `json:"format"`
	ResourceSpans    json.RawMessage `json:"resourceSpans"`
	ResourceMetrics  json.RawMessage `json:"resourceMetrics"`
	ResourceLogs     json.RawMessage `json:"resourceLogs"`
	ResourceProfiles json.RawMessage `json:"resourceProfiles"`
}

func readObject(raw json.RawMessage, source string) ([]Item, error) {
	var p probe
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	var sig model.Signal
	switch {
	case p.Format == bundle.Format:
		var b bundle.Bundle
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, err
		}
		recs, err := b.Read()
		if err != nil {
			return nil, err
		}
		return FromRecords(recs, source)
	case p.ResourceSpans != nil:
		sig = model.Traces
	case p.ResourceMetrics != nil:
		sig = model.Metrics
	case p.ResourceLogs != nil:
		sig = model.Logs
	case p.ResourceProfiles != nil:
		sig = model.Profiles
	default:
		return nil, errors.New("not a capture bundle or an OTLP/JSON export request")
	}
	return fromOTLP(sig, raw, source)
}

func fromOTLP(sig model.Signal, raw []byte, source string) ([]Item, error) {
	msg := model.NewRequest(sig)
	if err := otlpjson.Unmarshal(raw, msg); err != nil {
		return nil, err
	}
	return walk(msg, source), nil
}

func walk(msg proto.Message, source string) []Item {
	var out []Item
	model.Walk(msg, func(v *model.View) { out = append(out, Item{View: v, Source: source}) })
	return out
}
