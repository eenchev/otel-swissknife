// Package lint checks an OpenTelemetry Collector configuration: the YAML,
// the pipelines and their references, the OTTL of the transform and filter
// processors, and syntax that is deprecated or removed.
package lint

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Severities.
const (
	Error   = "error"   // the Collector refuses the config, or it is wrong
	Warning = "warning" // deprecated or removed syntax, or a likely mistake
)

// Diagnostic is one finding. Lines and columns count from 1; EndCol is
// after the last character.
type Diagnostic struct {
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Line     int    `json:"line"`
	Col      int    `json:"col"`
	EndLine  int    `json:"end_line"`
	EndCol   int    `json:"end_col"`
}

type linter struct {
	lines []string
	out   []Diagnostic
}

var yamlLine = regexp.MustCompile(`line (\d+)`)

// Lint checks a Collector configuration.
func Lint(src string) []Diagnostic {
	l := &linter{lines: strings.Split(src, "\n")}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		line := 1
		if m := yamlLine.FindStringSubmatch(err.Error()); m != nil {
			_, _ = fmt.Sscan(m[1], &line)
		}
		l.lineDiag(Error, line, strings.TrimPrefix(err.Error(), "yaml: "))
		return l.out
	}
	if len(doc.Content) == 0 {
		l.lineDiag(Error, 1, "the config is empty")
		return l.out
	}
	root := expand(doc.Content[0])
	if root.Kind != yaml.MappingNode {
		l.diag(Error, root, "the config must be a mapping of sections (receivers, exporters, service, ...)")
		return l.out
	}
	l.check(root)
	l.fieldSchema(root)
	sortDiags(l.out)
	return slices.Compact(l.out) // a finding in an anchor comes once for each alias
}

func sortDiags(ds []Diagnostic) {
	slices.SortStableFunc(ds, func(a, b Diagnostic) int {
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return a.Col - b.Col
	})
}

// diag adds a finding that covers node n (its first line).
func (l *linter) diag(sev string, n *yaml.Node, format string, args ...any) {
	d := Diagnostic{Severity: sev, Message: fmt.Sprintf(format, args...), Line: n.Line, Col: n.Column}
	d.EndLine, d.EndCol = d.Line, d.Col+1
	if n.Line >= 1 && n.Line <= len(l.lines) {
		text := l.lines[n.Line-1]
		end := utf8.RuneCountInString(strings.TrimRight(text, " \t\r")) + 1
		switch {
		case n.Kind == yaml.ScalarNode && n.Style == 0 && !strings.Contains(n.Value, "\n"):
			end = min(end, n.Column+utf8.RuneCountInString(n.Value))
		case n.Kind != yaml.ScalarNode:
			end = n.Column + 1
		}
		d.EndCol = max(end, d.Col+1)
	}
	l.out = append(l.out, d)
}

// lineDiag adds a finding that covers a whole line.
func (l *linter) lineDiag(sev string, line int, msg string) {
	d := Diagnostic{Severity: sev, Message: msg, Line: line, Col: 1, EndLine: line, EndCol: 2}
	if line >= 1 && line <= len(l.lines) {
		text := l.lines[line-1]
		ind := len(text) - len(strings.TrimLeft(text, " "))
		d.Col = ind + 1
		d.EndCol = max(utf8.RuneCountInString(strings.TrimRight(text, " \t\r"))+1, d.Col+1)
	}
	l.out = append(l.out, d)
}

// pairs gives the key and value nodes of a mapping.
func pairs(n *yaml.Node) [][2]*yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	out := make([][2]*yaml.Node, 0, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		out = append(out, [2]*yaml.Node{n.Content[i], n.Content[i+1]})
	}
	return out
}

// get returns the key and the value of key in mapping n.
func get(n *yaml.Node, key string) (k, v *yaml.Node) {
	for _, p := range pairs(n) {
		if p[0].Value == key {
			return p[0], p[1]
		}
	}
	return nil, nil
}

// componentType is the type of a component id "type/name".
func componentType(id string) string {
	t, _, _ := strings.Cut(id, "/")
	return t
}
