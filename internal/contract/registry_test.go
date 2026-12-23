package contract

import (
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/semconv"
)

func TestRegistryExample(t *testing.T) {
	c := example + "semconv.yaml"
	in := []string{example + "fixtures/checkout-metrics.json", example + "fixtures/traces.json"}
	code, out, errs := run(t, "", append([]string{"check", "-contract", c}, in...)...)
	for _, want := range []string{
		"FAIL  metrics follow the registry", "type attributes.checkout.items: has type string, want int",
		`unit metric.unit: is "1", want "{order}"`, `enum attributes.checkout.payment.method: "crypto"`,
		"PASS  spans follow the registry",
		"FAIL  server spans follow the checkout.server span (traces, warning)",
		"recommended attributes.checkout.items: is recommended by span checkout.server",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s%s", want, out, errs)
		}
	}
	if code != ExitFail {
		t.Errorf("exit %d", code)
	}
}

func TestRegistryOptions(t *testing.T) {
	const withPath = `rules: [{name: r, signal: traces, registry: {path: ./registry}}]`
	const noPath = `rules: [{name: r, signal: traces, registry: {strict: true}}]`
	if _, err := parse([]byte(withPath)); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("a path in the API: %v", err)
	}
	if _, err := parse([]byte(noPath)); err == nil || !strings.Contains(err.Error(), "contracts.registries") {
		t.Errorf("no registry: %v", err)
	}
	reg, err := semconv.Load("../semconv/testdata/registry")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseWith([]byte(noPath), Options{Registry: reg})
	if err != nil || c.Rules[0].reg != reg {
		t.Fatalf("proxy registry: %v", err)
	}
	res, err := Check(c, items())
	if err != nil || res.Rules[0].Status != StatusSkip {
		t.Errorf("result %+v %v", res, err)
	}
	two := `rules: [{name: a, signal: traces, registry: {path: ../semconv/testdata/registry}},
  {name: b, signal: logs, registry: {paths: [../semconv/testdata/registry]}}]`
	c, err = ParseWith([]byte(two), Options{Dir: "."})
	if err != nil || c.Rules[0].reg != c.Rules[1].reg {
		t.Errorf("shared registry: %v", err)
	}
	if _, err := ParseWith([]byte(`rules: [{signal: traces, registry: {path: /nope}}]`), Options{Dir: "."}); err == nil {
		t.Error("missing registry: no error")
	}
	for src, want := range map[string]string{
		`rules: [{signal: traces, registry: {path: ../../examples/contracts/registry, span: nope}}]`:          "has checkout.server",
		`rules: [{signal: logs, registry: {path: ../../examples/contracts/registry, span: checkout.server}}]`: "traces rule",
		`rules: [{signal: traces, registry: {path: ../semconv/testdata/registry, span: x}}]`:                  "no span definitions",
	} {
		if _, err := ParseWith([]byte(src), Options{Dir: "."}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", src, err)
		}
	}
	remote := `rules: [{signal: traces, registry: {path: "https://127.0.0.1:1/r.tar.gz"}}]`
	if _, err := ParseWith([]byte(remote), Options{Dir: "."}); err == nil || !strings.Contains(err.Error(), "-registry-download") {
		t.Errorf("remote without download: %v", err)
	}
	if _, err := ParseWith([]byte(remote), Options{Dir: ".", Download: true}); err == nil ||
		strings.Contains(err.Error(), "-registry-download") {
		t.Errorf("remote with download: %v", err)
	}
	if err := (&Contract{Rules: []Rule{{Signal: "traces", Registry: &RegistryRule{}}}}).Validate(); err == nil {
		t.Error("Validate without load: no error")
	}
}

// TestRemoteRegistryExample checks that the remote example does not
// connect to a network without -registry-download.
func TestRemoteRegistryExample(t *testing.T) {
	code, _, errs := run(t, "", "check", "-contract", example+"semconv-latest.yaml", example+"fixtures/traces.json")
	if code != 2 || !strings.Contains(errs, "-registry-download") {
		t.Fatalf("expect exit 2 with the download hint, got %d %q", code, errs)
	}
}
