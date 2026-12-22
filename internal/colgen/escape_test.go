package colgen

import (
	"strings"
	"testing"
)

// The Collector expands ${...} and reads $$ as $: the texts of the proxy
// are escaped, the placeholders of the secrets are not.
func TestEscapesDollars(t *testing.T) {
	res, m := genFrom(t, `
receivers:
  grpc: {listen: "127.0.0.1:4317", tokens: [abc]}
  http: {listen: "127.0.0.1:4318"}
processors:
  - {name: ids, type: transform, signal: traces, statements: ['replace_pattern(span.name, "/(x+)$", "/$${1}y$1")']}
sampling:
  tail:
    policies:
      - {name: a, type: string_attribute, string_attribute: {key: k, values: ["^x$"], enabled_regex_matching: true}}
destinations:
  - {name: out, endpoint: "h:4317", headers: {api-key: k}}
`)
	stmts, ok := at(m, "processors", "transform/ids", "trace_statements").([]any)
	if !ok || !equal(at(stmts[0], "statements"), []any{`replace_pattern(span.name, "/(x+)$$", "/$${1}y$$1")`}) {
		t.Errorf("statements %v", stmts)
	}
	if !strings.Contains(res.YAML, `^x$$`) {
		t.Errorf("the policy is not escaped:\n%s", res.YAML)
	}
	if got := at(m, "exporters", "otlp/out", "headers", "api-key"); got != "${env:OUT_API_KEY}" {
		t.Errorf("header %v", got)
	}
	if !hasNote(res, "are not in the config: grpc.") {
		t.Errorf("notes %q", res.Notes)
	}
}
