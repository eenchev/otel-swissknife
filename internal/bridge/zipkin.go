package bridge

import (
	"encoding/json"
	"fmt"
	"slices"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

type zipkinEndpoint struct {
	ServiceName string `json:"serviceName"`
	IPv4        string `json:"ipv4"`
	IPv6        string `json:"ipv6"`
	Port        int64  `json:"port"`
}

type zipkinSpan struct {
	TraceID        string            `json:"traceId"`
	ID             string            `json:"id"`
	ParentID       string            `json:"parentId"`
	Name           string            `json:"name"`
	Kind           string            `json:"kind"`
	Timestamp      int64             `json:"timestamp"` // µs
	Duration       int64             `json:"duration"`  // µs
	LocalEndpoint  *zipkinEndpoint   `json:"localEndpoint"`
	RemoteEndpoint *zipkinEndpoint   `json:"remoteEndpoint"`
	Tags           map[string]string `json:"tags"`
	Annotations    []struct {
		Timestamp int64  `json:"timestamp"`
		Value     string `json:"value"`
	} `json:"annotations"`
}

// Zipkin converts a Zipkin v2 JSON span list (POST /api/v2/spans).
func Zipkin(data []byte) (*coltracepb.ExportTraceServiceRequest, error) {
	var in []zipkinSpan
	if err := json.Unmarshal(data, &in); err != nil {
		return nil, fmt.Errorf("zipkin v2 JSON: %w", err)
	}
	g := newGroup("zipkin")
	for i := range in {
		sp, err := zipkinToSpan(&in[i])
		if err != nil {
			return nil, err
		}
		svc := ""
		if in[i].LocalEndpoint != nil {
			svc = in[i].LocalEndpoint.ServiceName
		}
		g.add(svc, func() *resourcepb.Resource { return resource(svc) }, sp)
	}
	return &coltracepb.ExportTraceServiceRequest{ResourceSpans: g.list()}, nil
}

func zipkinToSpan(z *zipkinSpan) (*tracepb.Span, error) {
	tid, err := hexID(z.TraceID, 16)
	if err != nil {
		return nil, err
	}
	sid, err := hexID(z.ID, 8)
	if err != nil {
		return nil, err
	}
	pid, err := hexID(z.ParentID, 8)
	if err != nil {
		return nil, err
	}
	sp := &tracepb.Span{
		TraceId: tid, SpanId: sid, ParentSpanId: pid, Name: z.Name, Kind: kind(z.Kind),
		StartTimeUnixNano: micros(z.Timestamp), EndTimeUnixNano: micros(z.Timestamp + z.Duration),
	}
	keys := make([]string, 0, len(z.Tags))
	for k := range z.Tags {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if k == "error" {
			sp.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: z.Tags[k]}
			continue
		}
		sp.Attributes = append(sp.Attributes, str(k, z.Tags[k]))
	}
	sp.Attributes = append(sp.Attributes, remote(z.RemoteEndpoint)...)
	for _, a := range z.Annotations {
		sp.Events = append(sp.Events, &tracepb.Span_Event{TimeUnixNano: micros(a.Timestamp), Name: a.Value})
	}
	return sp, nil
}

func remote(e *zipkinEndpoint) []*commonpb.KeyValue {
	if e == nil {
		return nil
	}
	var out []*commonpb.KeyValue
	if e.ServiceName != "" {
		out = append(out, str("peer.service", e.ServiceName))
	}
	if ip := e.IPv4 + e.IPv6; ip != "" {
		out = append(out, str("network.peer.address", ip))
	}
	if e.Port != 0 {
		out = append(out, intAttr("network.peer.port", e.Port))
	}
	return out
}
