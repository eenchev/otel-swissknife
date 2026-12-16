package config

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// refRe matches ${env:VAR}, ${VAR}, ${file:/path} and the escape $${...}.
var refRe = regexp.MustCompile(`\$?\$\{(?:(env|file):)?([^}]+)\}`)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// expandRefs replaces ${env:VAR} and ${VAR} with the variable's value and
// ${file:/path} with the file's content (without a trailing newline).
// $${...} stays as the text ${...}.
func expandRefs(s string) (string, error) {
	var err error
	out := refRe.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, "$$") {
			return m[1:]
		}
		sub := refRe.FindStringSubmatch(m)
		kind, name := sub[1], strings.TrimSpace(sub[2])
		if kind == "file" {
			b, e := os.ReadFile(name)
			if e != nil {
				err = fmt.Errorf("${file:%s}: %w", name, e)
				return ""
			}
			return strings.TrimRight(string(b), "\r\n")
		}
		if !envName.MatchString(name) {
			err = fmt.Errorf("%s: %q is not an environment variable name", m, name)
			return ""
		}
		return os.Getenv(name)
	})
	return out, err
}

// expandEnv is expandRefs without the error, to compare a file's text with
// a live value.
func expandEnv(s string) string {
	out, err := expandRefs(s)
	if err != nil {
		return s
	}
	return out
}

// expandNode expands the references in every scalar of a YAML document,
// so a value from a variable or a file (a PEM block, a token with
// quotes) is never read as YAML.
func expandNode(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		v, err := expandRefs(n.Value)
		if err != nil {
			return fmt.Errorf("line %d: %w", n.Line, err)
		}
		if v != n.Value {
			n.Value, n.Tag, n.Style = v, retag(v), 0
		}
		return nil
	}
	for _, c := range n.Content {
		if err := expandNode(c); err != nil {
			return err
		}
	}
	return nil
}

// retag gives an expanded value the type YAML would give it as plain text
// (so ${env:PORT} can be a number), but keeps text with several lines, or
// with YAML syntax in it, a string.
func retag(v string) string {
	if strings.Contains(v, "\n") || v == "" {
		return "!!str"
	}
	var x yaml.Node
	if err := yaml.Unmarshal([]byte(v), &x); err != nil || len(x.Content) == 0 ||
		x.Content[0].Kind != yaml.ScalarNode || x.Content[0].Value != v {
		return "!!str"
	}
	return x.Content[0].Tag
}

// expandDoc parses raw, expands its references and encodes it again.
// Text that is YAML only after the expansion (such as an unquoted
// ${env:VAR} in a { } mapping) is expanded as text, as before.
func expandDoc(raw []byte) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		s, rerr := expandRefs(string(raw))
		if rerr != nil {
			return nil, rerr
		}
		return []byte(s), nil
	}
	if len(doc.Content) == 0 {
		return raw, nil
	}
	if err := expandNode(&doc); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExpandYAML expands the ${env:VAR}, ${VAR} and ${file:/path} references
// of a YAML document, as Load does. Other programs (the MCP server) use it
// for their own config files.
func ExpandYAML(raw []byte) ([]byte, error) { return expandDoc(raw) }
