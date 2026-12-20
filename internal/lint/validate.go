package lint

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Validator runs `otelcol validate` of a real Collector binary: the
// Collector itself decodes every component config, so it finds unknown
// keys and bad values of all components that the binary has. The binary
// is external: this module needs no Collector dependency.
type Validator struct {
	// Binary is the path of a Collector binary, such as otelcol-contrib.
	Binary string
	// Timeout limits one run; 0 is 15 s.
	Timeout time.Duration
	// ExpandEnv lets the Collector expand ${env:...} and other
	// ${...} references with the environment of the command. Without it,
	// the references are escaped ($${...}) and stay text, and the
	// Collector runs with an empty environment: a config from a request
	// cannot read files or variables of the host.
	ExpandEnv bool
}

// maxOutput caps the output that Validate reads.
const maxOutput = 64 << 10

// Validate runs the binary on the config. It gives one diagnostic for
// each problem that the Collector reports, at the line of the component
// when it can find it. An error means that the binary did not run.
func (v Validator) Validate(ctx context.Context, src string) ([]Diagnostic, error) {
	if v.Binary == "" {
		return nil, errors.New("no Collector binary for otelcol validate")
	}
	f, err := os.CreateTemp("", "otelcol-validate-*.yaml")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	text := src
	if !v.ExpandEnv {
		text = EscapeRefs(src)
	}
	if _, err := f.WriteString(text); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	timeout := v.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, v.Binary, "validate", "--config=file:"+f.Name()) //nolint:gosec // operator binary
	if !v.ExpandEnv {
		cmd.Env = []string{}
	}
	var out capped
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil, nil
	case ctx.Err() != nil:
		return nil, fmt.Errorf("otelcol validate: no answer in %s", timeout)
	case !errors.As(err, &exit):
		return nil, fmt.Errorf("otelcol validate: %w", err)
	}
	ds := validateDiags(src, out.String())
	if len(ds) == 0 { // a failure without a message still fails
		ds = []Diagnostic{{
			Severity: Error, Message: fmt.Sprintf("otelcol validate: exit code %d", exit.ExitCode()),
			Line: 1, Col: 1, EndLine: 1, EndCol: 2,
		}}
	}
	return ds, nil
}

// capped keeps the first maxOutput bytes.
type capped struct{ bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := maxOutput - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// EscapeRefs escapes each ${...} reference as $${...}, so that the
// Collector keeps it as text. A reference that is already escaped stays.
func EscapeRefs(src string) string {
	var b strings.Builder
	dollars := 0
	for i := range len(src) {
		c := src[i]
		if c == '{' && dollars%2 == 1 {
			b.WriteByte('$')
		}
		if c == '$' {
			dollars++
		} else {
			dollars = 0
		}
		b.WriteByte(c)
	}
	return b.String()
}

var (
	// 'receivers' error reading configuration for "otlp": ...
	compRead = regexp.MustCompile(`^'(\w+)' error reading configuration for "([^"]+)"`)
	// 'receivers' unknown type: "nope" for id: "nope" (...)
	compType = regexp.MustCompile(`^'(\w+)' unknown type: "[^"]*" for id: "([^"]+)"`)
	// 'protocols.grpc' ...: the key path in the component.
	keyPath = regexp.MustCompile(`^'([\w./-]+)' `)
	// ... has invalid keys: bogus_key, other
	badKeys = regexp.MustCompile(`has invalid keys: ([\w./-]+)`)
)

// validateDiags turns the output of otelcol validate into diagnostics.
// The Collector prints a tree of "decoding failed ... error(s):" lines;
// the other lines are the problems. A problem is in the component of the
// last "error reading configuration" line before it, at the key path of
// the tree lines between them.
func validateDiags(src, out string) []Diagnostic {
	var doc yaml.Node
	_ = yaml.Unmarshal([]byte(src), &doc)
	var diags []Diagnostic
	var comp, sub []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "Error:"))
		if line == "" {
			continue
		}
		if m := compRead.FindStringSubmatch(line); m != nil {
			comp, sub = []string{m[1], m[2]}, nil
			continue
		}
		if strings.HasSuffix(line, "error(s):") {
			if m := keyPath.FindStringSubmatch(line); m != nil && comp != nil {
				sub = strings.Split(m[1], ".")
			}
			continue
		}
		diags = append(diags, validateDiag(&doc, comp, sub, line))
	}
	return diags
}

// validateDiag is one problem line in the component comp, under the key
// path sub.
func validateDiag(doc *yaml.Node, comp, sub []string, line string) Diagnostic {
	msg, path := line, []string{}
	if m := compType.FindStringSubmatch(line); m != nil {
		path = []string{m[1], m[2]}
	} else if comp != nil {
		// A key path ('protocols.grpc') starts at the component. A Go type
		// ('configgrpc.ServerConfig') is at the path of the tree line before.
		path = append(path, comp...)
		if m := keyPath.FindStringSubmatch(line); len(m) > 1 && strings.ToLower(m[1]) == m[1] {
			path = append(path, strings.Split(m[1], ".")...)
		} else {
			path = append(path, sub...)
		}
		if m := badKeys.FindStringSubmatch(line); m != nil {
			path = append(path, m[1])
		}
		msg = comp[0] + " " + comp[1] + ": " + line
	}
	ln, col := locate(doc, path)
	return Diagnostic{
		Severity: Error, Message: "otelcol validate: " + msg, Line: ln, Col: col, EndLine: ln, EndCol: col + 1,
	}
}

// locate finds the deepest key of the path in the YAML, as a line and a
// column. Without a match it is line 1.
func locate(doc *yaml.Node, path []string) (line, col int) {
	line, col = 1, 1
	if len(doc.Content) == 0 {
		return line, col
	}
	n := doc.Content[0]
	for _, key := range path {
		next := (*yaml.Node)(nil)
		for i := 0; n.Kind == yaml.MappingNode && i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				line, col, next = n.Content[i].Line, n.Content[i].Column, n.Content[i+1]
				break
			}
		}
		if next == nil {
			break
		}
		n = next
	}
	return line, col
}
