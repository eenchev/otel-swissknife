package config

import (
	"bytes"
	"regexp"

	"go.yaml.in/yaml/v3"
)

// strTag is the YAML tag of a string.
const strTag = "!!str"

// secretKeys are the config keys whose values are secrets. All values
// under a "headers" mapping are secrets too.
var secretKeys = map[string]bool{
	"password":       true,
	"password_hash":  true,
	"client_secret":  true,
	"session_secret": true,
	"secret_key":     true,
	"encryption_key": true,
	// previous_encryption_keys is a list: each item is a secret.
	"previous_encryption_keys": true,
	"tokens":                   true,
	"token":                    true,
}

// refOnly matches a value that is only a reference, for example
// ${env:TOKEN} or ${file:/secrets/key}. A reference is not a secret, so it
// stays.
var refOnly = regexp.MustCompile(`^\$\{[^}]+\}$`)

// RedactYAML replaces the secret values of a config document with
// <redacted>. References such as ${env:NAME} stay, and so do comments and
// the key order.
func RedactYAML(src []byte) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, err
	}
	redactNode(&doc, false)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), enc.Close()
}

// redactNode walks n; secret tells that n is the value of a secret key.
func redactNode(n *yaml.Node, secret bool) {
	switch n.Kind {
	case yaml.ScalarNode:
		if secret && n.Value != "" && !refOnly.MatchString(n.Value) {
			n.Value, n.Tag, n.Style = redactedValue, strTag, 0
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i].Value
			redactNode(n.Content[i+1], secret || secretKeys[k] || k == "headers")
		}
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, c := range n.Content {
			redactNode(c, secret)
		}
	case yaml.AliasNode:
	}
}
