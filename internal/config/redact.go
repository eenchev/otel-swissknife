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
	"tokens":         true,
	"token":          true,
}

// encryptionKeys are the secrets in an "encryption" mapping. Other
// mappings have keys with these names that are not secrets.
var encryptionKeys = map[string]bool{"key": true, "previous_keys": true}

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
	redactNode(&doc, "", false)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), enc.Close()
}

// redactNode walks n, the value of the key in; secret tells that in is a
// secret key.
func redactNode(n *yaml.Node, in string, secret bool) {
	switch n.Kind {
	case yaml.ScalarNode:
		if secret && n.Value != "" && !refOnly.MatchString(n.Value) {
			n.Value, n.Tag, n.Style = redactedValue, strTag, 0
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i].Value
			redactNode(n.Content[i+1], k, secret || secretKeys[k] || k == "headers" || (in == "encryption" && encryptionKeys[k]))
		}
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, c := range n.Content {
			redactNode(c, in, secret)
		}
	case yaml.AliasNode:
	}
}
