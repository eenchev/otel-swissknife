package contract

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpgrpc"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
)

// envSend makes the test binary an exporter: it sends this OTLP/JSON
// file to OTEL_EXPORTER_OTLP_ENDPOINT, as an SDK does, and stops.
const envSend = "OSK_TEST_SEND"

func TestMain(m *testing.M) {
	if path := os.Getenv(envSend); path != "" {
		if err := send(path); err != nil {
			os.Stderr.WriteString("send: " + err.Error() + "\n")
			os.Exit(3)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func send(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	req := &coltracepb.ExportTraceServiceRequest{}
	if err := otlpjson.Unmarshal(data, req); err != nil {
		return err
	}
	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	switch os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL") {
	case ProtoGRPC:
		conn, err := grpc.NewClient(strings.TrimPrefix(endpoint, "http://"),
			grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			return err
		}
		defer conn.Close()
		return conn.Invoke(context.Background(), otlpgrpc.Method(model.Traces), req, &coltracepb.ExportTraceServiceResponse{})
	case ProtoJSON:
		return post(endpoint, "application/json", data)
	}
	body, err := proto.Marshal(req)
	if err != nil {
		return err
	}
	return post(endpoint, "application/x-protobuf", body)
}

func post(endpoint, ct string, body []byte) error {
	resp, err := http.Post(endpoint+model.Traces.HTTPPath(), ct, bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &os.PathError{Op: "post", Path: endpoint, Err: os.ErrInvalid}
	}
	return nil
}

func TestMainRun(t *testing.T) {
	contract := example + "checkout.yaml"
	for _, p := range []string{ProtoHTTP, ProtoJSON, ProtoGRPC} {
		t.Run(p, func(t *testing.T) {
			t.Setenv(envSend, example+"fixtures/traces.json")
			t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "http://elsewhere:4318")
			code, out, errs := run(t, "", "run", "-contract", contract, "-protocol", p, "-drain", "0",
				"--", os.Args[0])
			if code != ExitPass || !strings.Contains(out, `Contract "checkout" PASSED`) {
				t.Fatalf("exit %d\n%s%s", code, out, errs)
			}
		})
	}
	t.Setenv(envSend, example+"fixtures/bad-traces.json")
	code, out, errs := run(t, "", "run", "-contract", contract, "-drain", "0", "-format", "markdown", "--", os.Args[0])
	if code != ExitFail || !strings.Contains(out, "### ❌ Contract `checkout`") || !strings.Contains(out, "<details>") {
		t.Fatalf("bad: exit %d\n%s%s", code, out, errs)
	}
}

func TestMainRunCommandFails(t *testing.T) {
	t.Setenv(envSend, "missing.json")
	c := writeContract(t, `rules: [{signal: traces, require: [name]}]`)
	code, _, errs := run(t, "", "run", "-contract", c, "-drain", "0", "--", os.Args[0])
	if code != ExitFail || !strings.Contains(errs, "the command failed") {
		t.Fatalf("exit %d\n%s", code, errs)
	}
	// -duration stops a command that does not stop by itself, and that is
	// not a failure.
	start := time.Now()
	code, _, errs = run(t, "", "run", "-contract", c, "-drain", "0", "-duration", "200ms", "--", "sleep", "30")
	if code != ExitPass || time.Since(start) > 10*time.Second {
		t.Fatalf("duration: exit %d after %s\n%s", code, time.Since(start), errs)
	}
}

func TestMainRunErrors(t *testing.T) {
	c := example + "checkout.yaml"
	for _, args := range [][]string{
		{"run", "-contract", c},
		{"run", "--", "true"},
		{"run", "-contract", c, "-protocol", "udp", "--", "true"},
		{"run", "-contract", c, "-format", "xml", "--", "true"},
		{"run", "-contract", c, "-drain", "0", "--", "/no/such/command"},
		{"run", "-contract", c, "-drain", "0", "-baseline", "missing.json", "--", "true"},
	} {
		if code, _, _ := run(t, "", args...); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", args, code, ExitUsage)
		}
	}
}

func TestSinkRefuses(t *testing.T) {
	s := &sink{}
	endpoint, closeAll, err := s.listen(context.Background(), ProtoHTTP)
	if err != nil {
		t.Fatal(err)
	}
	defer closeAll()
	if err := post(endpoint, "application/x-protobuf", []byte("not protobuf")); err == nil {
		t.Error("bad body: no error")
	}
	resp, err := http.Get(endpoint + "/v1/traces")
	if err != nil || resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET: %v %v", resp, err)
	}
	resp.Body.Close()
	if err := post(endpoint+"/nope", "application/json", []byte("{}")); err == nil {
		t.Error("bad path: no error")
	}
	if s.failure() == "" || len(s.collected()) != 0 {
		t.Errorf("failure %q, items %d", s.failure(), len(s.collected()))
	}
}

func TestChildEnv(t *testing.T) {
	env := childEnv([]string{
		"PATH=/bin", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=x", "OTEL_EXPORTER_OTLP_PROTOCOL=grpc",
		"OTEL_EXPORTER_OTLP_HEADERS=a=b", "OTEL_SERVICE_NAME=svc",
	}, "http://127.0.0.1:1", ProtoHTTP)
	want := []string{
		"PATH=/bin", "OTEL_EXPORTER_OTLP_HEADERS=a=b", "OTEL_SERVICE_NAME=svc",
		"OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:1", "OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf",
		"OTEL_EXPORTER_OTLP_INSECURE=true",
	}
	if strings.Join(env, " ") != strings.Join(want, " ") {
		t.Errorf("env %v", env)
	}
}

func TestBaseline(t *testing.T) {
	contract := example + "checkout.yaml"
	bad := example + "fixtures/bad-traces.json"
	code, out, _ := run(t, "", "check", "-contract", contract, "-format", "json", bad)
	if code != ExitFail {
		t.Fatalf("exit %d", code)
	}
	base := filepath.Join(t.TempDir(), "baseline.json")
	if err := os.WriteFile(base, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	// All problems are known: the check passes.
	code, out, errs := run(t, "", "check", "-contract", contract, "-baseline", base, "-format", "json", bad)
	var res []Result
	if code != ExitPass || json.Unmarshal([]byte(out), &res) != nil {
		t.Fatalf("with baseline: exit %d\n%s%s", code, out, errs)
	}
	known := 0
	for _, rr := range res[0].Rules {
		known += rr.Known
		if len(rr.Problems) != 0 || rr.Violations != 0 || rr.Failed != 0 {
			t.Errorf("rule %q still has problems", rr.Name)
		}
	}
	if known == 0 {
		t.Error("no known violations")
	}
	// A problem that is not in the baseline fails.
	strict := writeContract(t, `name: checkout
rules: [{name: HTTP server spans, signal: traces, require: [attributes.no.such.key]}]`)
	if code, _, _ := run(t, "", "check", "-contract", strict, "-baseline", base, bad); code != ExitFail {
		t.Errorf("new problem: exit %d", code)
	}
	bogus := writeContract(t, "not json")
	if code, _, _ := run(t, "", "check", "-contract", contract, "-baseline", bogus, bad); code != ExitUsage {
		t.Errorf("bad baseline: exit %d", code)
	}
}

func TestReports(t *testing.T) {
	dir := t.TempDir()
	sarif, md := filepath.Join(dir, "r.sarif"), filepath.Join(dir, "r.md")
	code, out, errs := run(t, "", "check", "-contract", example+"checkout.yaml", "-report", "sarif:"+sarif,
		"-report", "markdown:"+md, example+"fixtures/traces.json")
	if code != ExitPass || !strings.Contains(out, "PASSED") {
		t.Fatalf("exit %d\n%s%s", code, out, errs)
	}
	for _, p := range []string{sarif, md} {
		if data, err := os.ReadFile(p); err != nil || len(data) == 0 {
			t.Errorf("%s: %v", p, err)
		}
	}
	for _, rep := range []string{"sarif", "xml:x", "sarif:", "sarif:" + dir + "/no/such/dir/r"} {
		if code, _, _ := run(t, "", "check", "-contract", example+"checkout.yaml", "-report", rep,
			example+"fixtures/traces.json"); code != ExitUsage {
			t.Errorf("%s: exit %d", rep, code)
		}
	}
}

func TestSARIF(t *testing.T) {
	contract := example + "checkout.yaml"
	code, out, _ := run(t, "", "check", "-contract", contract, "-format", "sarif", example+"fixtures/bad-traces.json")
	var log sarifLog
	if code != ExitFail || json.Unmarshal([]byte(out), &log) != nil {
		t.Fatalf("exit %d\n%s", code, out)
	}
	r := log.Runs[0]
	if log.Version != "2.1.0" || len(r.Results) == 0 || len(r.Tool.Driver.Rules) != 5 {
		t.Fatalf("sarif %+v", log)
	}
	first := r.Results[0]
	loc := first.Locations[0].Physical
	if first.Level != "error" || !strings.HasPrefix(first.RuleID, "checkout/") ||
		!strings.HasSuffix(loc.Artifact.URI, "examples/contracts/checkout.yaml") || loc.Region.StartLine < 2 {
		t.Errorf("first result %+v", first)
	}
	if lines := ruleLines("missing.yaml"); len(lines) != 0 {
		t.Errorf("missing file: %v", lines)
	}
	if u := sarifURI(Result{Contract: "c"}); u != "c" {
		t.Errorf("uri %q", u)
	}
}

func writeContract(t *testing.T, src string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
