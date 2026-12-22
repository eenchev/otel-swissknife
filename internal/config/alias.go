package config

import (
	"slices"

	"go.yaml.in/yaml/v3"
)

// resolveAliases replaces the aliases (*name) and the merge keys (<<) of a
// document with the values that they stand for, and removes the anchors. A
// save merges the live values key by key into the file: this keeps the
// ${env:VAR} references of a shared mapping, and no section of the file
// loses an anchor that another section had. A document without aliases
// stays as it is.
func resolveAliases(doc *yaml.Node) error {
	if !hasAlias(doc) {
		return nil
	}
	// The decoder refuses an anchor that contains itself and a document
	// that grows too much: the copies below are then safe.
	var v any
	if err := doc.Decode(&v); err != nil {
		return err
	}
	*doc = *resolved(doc)
	return nil
}

func hasAlias(n *yaml.Node) bool {
	return n.Kind == yaml.AliasNode || slices.ContainsFunc(n.Content, hasAlias)
}

// resolved is a deep copy of n with no aliases, merge keys and anchors.
func resolved(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		out := resolved(n.Alias)
		// The comments of the anchor stay with the anchor.
		out.HeadComment, out.LineComment, out.FootComment = n.HeadComment, n.LineComment, n.FootComment
		return out
	}
	out := *n
	out.Anchor, out.Content = "", make([]*yaml.Node, 0, len(n.Content))
	for _, c := range n.Content {
		out.Content = append(out.Content, resolved(c))
	}
	if n.Kind == yaml.MappingNode {
		out.Content = expandMerge(out.Content)
	}
	return &out
}

// expandMerge puts the keys of the "<<" mappings in place of the merge key.
// The own keys of the mapping win, then the first mapping of a list.
func expandMerge(content []*yaml.Node) []*yaml.Node {
	own := &yaml.Node{Kind: yaml.MappingNode, Content: content}
	out := &yaml.Node{Kind: yaml.MappingNode}
	for i := 0; i+1 < len(content); i += 2 {
		k, v := content[i], content[i+1]
		if k.Tag != "!!merge" {
			out.Content = append(out.Content, k, v)
			continue
		}
		from := []*yaml.Node{v}
		if v.Kind == yaml.SequenceNode {
			from = v.Content
		}
		for _, m := range from {
			for j := 0; j+1 < len(m.Content); j += 2 {
				if key := m.Content[j].Value; lookup(own, key) == nil && lookup(out, key) == nil {
					out.Content = append(out.Content, m.Content[j], m.Content[j+1])
				}
			}
		}
	}
	return out.Content
}
