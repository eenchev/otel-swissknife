package pii

import (
	"slices"
	"strings"
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func TestScrub(t *testing.T) {
	got, n := Scrub("mail jane@example.com or bob@example.org, card 4111 1111 1111 1111, id 1234567890123")
	if n != 3 || strings.Contains(got, "@") || strings.Contains(got, "4111") || !strings.Contains(got, "1234567890123") {
		t.Errorf("got %q, %d", got, n)
	}
	if got, n := Scrub("nothing here"); n != 0 || got != "nothing here" {
		t.Errorf("clean: %q %d", got, n)
	}
	if !IsSecretKey("db.password") || IsSecretKey("http.method") {
		t.Error("IsSecretKey")
	}
}

func TestScrubMessage(t *testing.T) {
	list := &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{ArrayValue: &commonpb.ArrayValue{
		Values: []*commonpb.AnyValue{{Value: &commonpb.AnyValue_StringValue{StringValue: "x jane@example.com"}}},
	}}}
	sp := testutil.Span(1, 1, 0, "op", tracepb.Span_SPAN_KIND_SERVER, 1, false,
		testutil.Str("db.password", "hunter2"),
		testutil.Str("api.token", "***"),
		testutil.Int("auth.token", 42),
		testutil.Str("user.id", "u-17"),
		testutil.Str("http.url", "https://x/?mail=jane@example.com"),
		&commonpb.KeyValue{Key: "list", Value: list},
		testutil.Str("http.method", "GET"),
	)
	sp.Events = []*tracepb.Span_Event{{Name: "e", Attributes: []*commonpb.KeyValue{testutil.Str("email", "bob@example.org")}}}
	req := testutil.Traces("svc", sp)
	n := ScrubMessage(req, map[string]bool{"user.id": true})
	attrs := map[string]*commonpb.AnyValue{}
	for _, kv := range sp.GetAttributes() {
		attrs[kv.GetKey()] = kv.GetValue()
	}
	if n != 6 {
		t.Errorf("masked %d values, want 6", n)
	}
	for k, want := range map[string]string{
		"db.password": Mask, "api.token": "***", "auth.token": Mask, "user.id": Mask,
		"http.url": "https://x/?mail=" + Mask, "http.method": "GET",
	} {
		if got := attrs[k].GetStringValue(); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if s := list.GetArrayValue().GetValues()[0].GetStringValue(); s != "x "+Mask {
		t.Errorf("list: %q", s)
	}
	if s := sp.GetEvents()[0].GetAttributes()[0].GetValue().GetStringValue(); s != Mask {
		t.Errorf("event: %q", s)
	}
	if req.GetResourceSpans()[0].GetResource().GetAttributes()[0].GetValue().GetStringValue() != "svc" {
		t.Error("service name changed")
	}
}

func TestScrubJSON(t *testing.T) {
	tree := map[string]any{
		"peer":    "10.1.2.3:4000",
		"headers": map[string]any{"authorization": "Bearer abc", "x-api-key": "***", "user-agent": "curl"},
		"list":    []any{"jane@example.com", 3.0},
		"custom":  "keep me",
		"id":      7.0,
	}
	out, n := ScrubJSON(tree, map[string]bool{"custom": true})
	m, _ := out.(map[string]any)
	h, _ := m["headers"].(map[string]any)
	l, _ := m["list"].([]any)
	if n != 4 || m["peer"] != Mask+":4000" || h["authorization"] != Mask || h["x-api-key"] != "***" ||
		h["user-agent"] != "curl" || l[0] != Mask || m["custom"] != Mask || m["id"] != 7.0 {
		t.Errorf("%d %+v", n, m)
	}
}

func TestScrubMessageTexts(t *testing.T) {
	sp := testutil.Span(1, 1, 0, "GET /u/jane@example.com", tracepb.Span_SPAN_KIND_SERVER, 1, true)
	sp.Status.Message = "no user bob@example.org"
	if n := ScrubMessage(testutil.Traces("svc", sp), nil); n != 2 || sp.GetName() != "GET /u/"+Mask ||
		sp.GetStatus().GetMessage() != "no user "+Mask {
		t.Errorf("%d %q %q", n, sp.GetName(), sp.GetStatus().GetMessage())
	}
	p := testutil.Profiles("svc", "cpu", 1, testutil.Stack{Frames: []string{"main", "load jane@example.com"}, Value: 1})
	if n := ScrubMessage(p, nil); n != 1 || slices.Contains(p.GetDictionary().GetStringTable(), "load jane@example.com") {
		t.Errorf("profiles: %d %v", n, p.GetDictionary().GetStringTable())
	}
}
