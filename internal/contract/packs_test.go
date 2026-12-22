package contract

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/compression"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func TestInclude(t *testing.T) {
	code, out, errs := run(t, "", "check", "-contract", example+"cart.yaml", example+"fixtures/traces.json")
	if code != ExitPass || !strings.Contains(out, `Contract "cart" PASSED`) ||
		!strings.Contains(out, "PASS  HTTP server spans") || !strings.Contains(out, "PASS  checkout spans exist") {
		t.Fatalf("exit %d\n%s%s", code, out, errs)
	}
	if code, _, _ := run(t, "", "check", "-contract", example+"cart.yaml", example+"fixtures/bad-traces.json"); code != ExitFail {
		t.Errorf("bad: exit %d", code)
	}
	if _, err := parse([]byte("include: [x.yaml]\nrules: [{signal: traces, min_items: 1}]")); err == nil ||
		!strings.Contains(err.Error(), "only a contract file") {
		t.Errorf("API include: %v", err)
	}
	dir := t.TempDir()
	write := func(name, src string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	loop := write("a.yaml", "include: [a.yaml]\nrules: [{name: r, signal: traces}]")
	dup := write("dup.yaml", "include: ["+filepath.Join("..", filepath.Base(dir), "a2.yaml")+"]\nrules: [{name: r, signal: traces}]")
	write("a2.yaml", "rules: [{name: r, signal: traces}]")
	missing := write("m.yaml", "include: [nope.yaml]\nrules: [{name: r, signal: traces}]")
	for p, want := range map[string]string{loop: "levels", dup: "two rules", missing: "include"} {
		code, _, errs := run(t, "", "check", "-contract", p, example+"fixtures/traces.json")
		if code != ExitUsage || !strings.Contains(errs, want) {
			t.Errorf("%s: exit %d %s", filepath.Base(p), code, errs)
		}
	}
}

func TestProtobufInput(t *testing.T) {
	pb := example + "fixtures/traces.pb"
	code, out, errs := run(t, "", "check", "-contract", example+"checkout.yaml", pb, example+"fixtures/metrics.json")
	if code != ExitPass || !strings.Contains(out, "5 items") {
		t.Fatalf("length-prefixed: exit %d\n%s%s", code, out, errs)
	}
	data, err := os.ReadFile(pb)
	if err != nil {
		t.Fatal(err)
	}
	// One message without a prefix, from stdin: needs -signal.
	one := data[4 : len(data)/2]
	if code, _, errs := run(t, string(one), "check", "-contract", example+"checkout.yaml", "-"); code != ExitUsage ||
		!strings.Contains(errs, "set -signal") {
		t.Errorf("no signal: exit %d %s", code, errs)
	}
	code, out, _ = run(t, string(one), "check", "-contract", example+"checkout.yaml", "-signal", "traces", "-")
	if !strings.Contains(out, "2 items") {
		t.Errorf("one message: exit %d\n%s", code, out)
	}
	for _, args := range [][]string{
		{"-signal", "spans", "-"},
		{"-signal", "metrics", "-"},
	} {
		if code, _, _ := run(t, string(one), append([]string{"check", "-contract", example + "checkout.yaml"}, args...)...); code != ExitUsage {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	// The zstd forms of the file exporter: one zstd stream (with the
	// native compression gate) and length-prefixed zstd frames (without).
	z := func(b []byte) []byte {
		out, err := compression.Encode(compression.Zstd, b)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	js, _ := os.ReadFile(example + "fixtures/traces.json")
	prefixed := func(frames ...[]byte) string {
		var out []byte
		for _, f := range frames {
			out = binary.BigEndian.AppendUint32(out, uint32(len(f)))
			out = append(out, f...)
		}
		return string(out)
	}
	for name, in := range map[string]string{
		"stream of protobuf": string(z(data)),
		"stream of JSON":     string(z(js)),
		"frames":             prefixed(z(one), z(js)),
	} {
		code, out, errs := run(t, in, "check", "-contract", example+"checkout.yaml", "-signal", "traces", "-")
		if code != ExitPass || !strings.Contains(out, "items") {
			t.Errorf("%s: exit %d\n%s%s", name, code, out, errs)
		}
	}
	if code, _, _ := run(t, string(zstdMagic)+"junk", "check", "-contract", example+"checkout.yaml", "-"); code != ExitUsage {
		t.Errorf("bad zstd: exit %d", code)
	}
	if got := frames([]byte{0, 0}); len(got) != 1 {
		t.Errorf("short data: %d frames", len(got))
	}
}

func TestFixture(t *testing.T) {
	code, out, errs := run(t, "", "fixture", example+"fixtures/traces.pb")
	if code != ExitPass || strings.Count(out, "\n") != 2 || !strings.HasPrefix(out, `{"resourceSpans"`) {
		t.Fatalf("exit %d\n%s%s", code, out, errs)
	}
	// The fixture passes the same contract as its source.
	code, res, _ := run(t, out, "check", "-contract", example+"checkout.yaml", "-", example+"fixtures/metrics.json")
	if code != ExitPass {
		t.Errorf("check of the fixture: %d\n%s", code, res)
	}
	src, _ := os.ReadFile(example + "fixtures/bad-traces.json")
	_, plain, _ := run(t, string(src), "fixture", "-")
	_, red, _ := run(t, string(src), "fixture", "-redact", "-")
	if !strings.Contains(plain, "@") || strings.Contains(red, "a@example.com") || plain == red {
		t.Errorf("redact:\n%s\n%s", plain, red)
	}
	var b bytes.Buffer
	if err := writeFixture(&b, []Item{{}}, false); err != nil || b.Len() != 0 {
		t.Errorf("item without request: %v %q", err, b.String())
	}
	if code, _, _ := run(t, "", "fixture"); code != ExitUsage {
		t.Errorf("no input: exit %d", code)
	}
}

// A protobuf request with a first resource of 123 bytes starts with the
// bytes "\n{", as JSON can.
func TestProtobufLikeJSON(t *testing.T) {
	for n := range 200 {
		msg := testutil.Traces(strings.Repeat("s", n), testutil.Span(1, 1, 0, "x", tracepb.Span_SPAN_KIND_SERVER, 1, false))
		data, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		if items, err := ReadAs(bytes.NewReader(data), "x.pb", model.Traces); err != nil || len(items) != 1 {
			t.Errorf("service name of %d bytes: %d items, %v", n, len(items), err)
		}
	}
	for _, s := range []string{"\n{ \"resourceSpans\": [] }", "{}"} {
		if !isJSON([]byte(s)) {
			t.Errorf("%q is JSON", s)
		}
	}
}
