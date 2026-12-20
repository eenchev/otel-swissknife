package lint

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const validateSrc = `receivers:
  otlp:
    protocols:
      grpc:
        endpoint: 127.0.0.1:4317
        bogus_key: 1
exporters:
  debug:
    verbosity: loud
processors:
  batch:
    timeout: notaduration
service:
  pipelines:
    traces:
      receivers: [otlp]
      processors: [batch]
      exporters: [debug]
`

// validateOut is the output of otelcol 0.167.0 for validateSrc.
const validateOut = `Error: failed to get config: cannot unmarshal the configuration: decoding failed due to the following error(s):

'receivers' error reading configuration for "otlp": decoding failed due to the following error(s):

'protocols.grpc' decoding failed due to the following error(s):

'configgrpc.ServerConfig' has invalid keys: bogus_key
'processors' error reading configuration for "batch": decoding failed due to the following error(s):

'timeout' time: invalid duration
'exporters' error reading configuration for "debug": decoding failed due to the following error(s):

'verbosity' unknown metrics level "loud"
`

func TestValidateDiags(t *testing.T) {
	ds := validateDiags(validateSrc, validateOut)
	want := []struct {
		line, col int
		msg       string
	}{
		{6, 9, "otelcol validate: receivers otlp: 'configgrpc.ServerConfig' has invalid keys: bogus_key"},
		{12, 5, "otelcol validate: processors batch: 'timeout' time: invalid duration"},
		{9, 5, `otelcol validate: exporters debug: 'verbosity' unknown metrics level "loud"`},
	}
	if len(ds) != len(want) {
		t.Fatalf("diagnostics: %+v", ds)
	}
	for i, w := range want {
		d := ds[i]
		if d.Line != w.line || d.Col != w.col || d.Message != w.msg || d.Severity != Error {
			t.Errorf("%d: got %+v, want %+v", i, d, w)
		}
	}
}

func TestValidateDiagsUnknownType(t *testing.T) {
	src := "receivers:\n  nope: {}\nservice: {}\n"
	out := `Error: failed to get config: cannot unmarshal the configuration: decoding failed due to the following error(s):

'receivers' unknown type: "nope" for id: "nope" (valid values: [otlp nop])
`
	ds := validateDiags(src, out)
	if len(ds) != 1 || ds[0].Line != 2 || !strings.Contains(ds[0].Message, `unknown type: "nope"`) {
		t.Errorf("got %+v", ds)
	}
	// A problem outside a component is at line 1, also for a config that
	// does not parse.
	ds = validateDiags("receivers:\n  otlp:\n    protocols:\n      htttp: {}\n",
		"'receivers' error reading configuration for \"otlp\": decoding failed due to the following error(s):\n\n"+
			"'protocols.grpc' decoding failed due to the following error(s):\n\n"+
			"'protocols' has invalid keys: htttp\n")
	if len(ds) != 1 || ds[0].Line != 4 || ds[0].Col != 7 {
		t.Errorf("bad key under a key path: %+v", ds)
	}
	ds = validateDiags(": [", "Error: service::pipelines::traces: references receiver \"x\" which is not configured\n")
	if len(ds) != 1 || ds[0].Line != 1 || !strings.Contains(ds[0].Message, "references receiver") {
		t.Errorf("got %+v", ds)
	}
}

func TestEscapeRefs(t *testing.T) {
	for in, want := range map[string]string{
		"a: ${env:HOME}":   "a: $${env:HOME}",
		"a: $${env:HOME}":  "a: $${env:HOME}",
		"a: $$${env:HOME}": "a: $$$${env:HOME}",
		"a: $HOME {x}":     "a: $HOME {x}",
		"a: ${x} ${y}":     "a: $${x} $${y}",
	} {
		if got := EscapeRefs(in); got != want {
			t.Errorf("EscapeRefs(%q) = %q, want %q", in, got, want)
		}
	}
}

// fakeCollector writes a shell script that acts as otelcol validate.
func fakeCollector(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/sh")
	}
	p := filepath.Join(t.TempDir(), "otelcol")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestValidatorRun(t *testing.T) {
	ctx := context.Background()
	ok := fakeCollector(t, `[ "$1" = validate ] || exit 9
case "$2" in --config=file:*) ;; *) exit 9 ;; esac
[ -z "$HOME$OSK_SECRET" ] || exit 8
exit 0`)
	t.Setenv("OSK_SECRET", "x")
	if ds, err := (Validator{Binary: ok}).Validate(ctx, validateSrc); err != nil || ds != nil {
		t.Errorf("valid config: %v %v", ds, err)
	}
	// With ExpandEnv the Collector gets the environment.
	ds, err := (Validator{Binary: ok, ExpandEnv: true}).Validate(ctx, validateSrc)
	if err != nil || len(ds) != 1 || ds[0].Line != 1 {
		t.Errorf("expand env: %v %v", ds, err)
	}
	bad := fakeCollector(t, "printf '%s' \""+strings.ReplaceAll(validateOut, `"`, `\"`)+"\" >&2\nexit 1")
	ds, err = (Validator{Binary: bad}).Validate(ctx, validateSrc)
	if err != nil || len(ds) != 3 {
		t.Errorf("invalid config: %+v %v", ds, err)
	}
}

func TestValidatorEscapes(t *testing.T) {
	// The script fails when the config file holds an unescaped ref.
	bin := fakeCollector(t, `f=${2#--config=file:}
while IFS= read -r l; do case "$l" in *'$${env:HOME}'*) exit 0 ;; esac; done < "$f"
exit 1`)
	ds, err := (Validator{Binary: bin}).Validate(context.Background(), "a: ${env:HOME}\n")
	if err != nil || ds != nil {
		t.Errorf("escaped ref: %v %v", ds, err)
	}
}

func TestValidatorErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := (Validator{}).Validate(ctx, ""); err == nil {
		t.Error("no binary: no error")
	}
	if _, err := (Validator{Binary: filepath.Join(t.TempDir(), "none")}).Validate(ctx, ""); err == nil {
		t.Error("missing binary: no error")
	}
	slow := fakeCollector(t, "while :; do :; done")
	_, err := (Validator{Binary: slow, Timeout: 100 * time.Millisecond}).Validate(ctx, "")
	if err == nil || !strings.Contains(err.Error(), "no answer") {
		t.Errorf("timeout: %v", err)
	}
}

func TestCappedOutput(t *testing.T) {
	c := capped{limit: maxOutput}
	big := strings.Repeat("x", maxOutput+10)
	if n, _ := c.Write([]byte(big)); n != len(big) || c.Len() != maxOutput {
		t.Errorf("wrote %d, kept %d", n, c.Len())
	}
	_, _ = c.Write([]byte("more"))
	if c.Len() != maxOutput {
		t.Errorf("kept %d", c.Len())
	}
}

func TestProbe(t *testing.T) {
	ctx := context.Background()
	good := fakeCollector(t, `[ "$1" = components ] || exit 9
echo 'buildinfo:'
echo '    command: otelcol-contrib'
echo '    description: OpenTelemetry Collector Contrib'
echo '    version: 0.167.0'
echo 'receivers:'
echo '    - name: otlp'
echo 'exporters:'
echo '    - name: debug'
echo '    - name: otlp'`)
	info, err := (Validator{Binary: good}).Probe(ctx)
	if err != nil || info.Command != "otelcol-contrib" || info.Version != "0.167.0" || info.Components != 3 || info.Path != good {
		t.Errorf("good: %+v %v", info, err)
	}
	for name, body := range map[string]string{
		"fails":        "exit 1",
		"no buildinfo": "echo hello",
		"no exporters": "echo 'buildinfo:'; echo '  command: x'; echo '  version: 1'; echo 'receivers:'; echo '  - name: a'",
	} {
		if _, err := (Validator{Binary: fakeCollector(t, body)}).Probe(ctx); err == nil ||
			!strings.Contains(err.Error(), "is not an OpenTelemetry Collector") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := (Validator{}).Probe(ctx); err == nil {
		t.Error("no binary: no error")
	}
}

// TestValidateRealCollector runs a real Collector binary, when
// OSK_OTELCOL names one (see make conformance).
func TestValidateRealCollector(t *testing.T) {
	bin := os.Getenv("OSK_OTELCOL")
	if bin == "" {
		t.Skip("set OSK_OTELCOL to a Collector binary")
	}
	if info, err := (Validator{Binary: bin}).Probe(context.Background()); err != nil || info.Components < 5 {
		t.Fatalf("probe: %+v %v", info, err)
	}
	ds, err := (Validator{Binary: bin}).Validate(context.Background(), validateSrc)
	if err != nil {
		t.Fatal(err)
	}
	lines := map[int]bool{}
	for _, d := range ds {
		lines[d.Line] = true
	}
	if !lines[6] || !lines[12] {
		t.Errorf("diagnostics: %+v", ds)
	}
	src := "receivers:\n  otlp:\n    protocols:\n      grpc:\n        endpoint: ${env:HOME}:4317\n" +
		"exporters:\n  debug: {}\nservice:\n  pipelines:\n    traces:\n      receivers: [otlp]\n      exporters: [debug]\n"
	if ds, err := (Validator{Binary: bin}).Validate(context.Background(), src); err != nil || len(ds) != 0 {
		t.Errorf("escaped env ref: %+v %v", ds, err)
	}
}
