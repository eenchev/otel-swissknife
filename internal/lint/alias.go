package lint

import "go.yaml.in/yaml/v3"

// maxNodes is the most YAML nodes after the expansion of the aliases: a
// small text with aliases of aliases can expand to millions of nodes.
const maxNodes = 200_000

const mergeTag = "!!merge"

// expander replaces the aliases (*name) and the merge keys (<<) of a YAML
// tree with what they stand for, as the Collector does when it reads the
// config. The lines stay those of the anchor.
type expander struct {
	left int
	open map[*yaml.Node]bool // the nodes above: an anchor can hold itself
}

// expand returns the expanded tree. n is not changed.
func expand(n *yaml.Node) *yaml.Node {
	x := &expander{left: maxNodes, open: map[*yaml.Node]bool{}}
	return x.node(n)
}

func (x *expander) node(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	x.left--
	if len(n.Content) == 0 {
		return n
	}
	out := *n
	out.Content = nil
	if x.left <= 0 || x.open[n] {
		return &out
	}
	x.open[n] = true
	defer delete(x.open, n)
	if n.Kind != yaml.MappingNode {
		for _, c := range n.Content {
			out.Content = append(out.Content, x.node(c))
		}
		return &out
	}
	var merged []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], x.node(n.Content[i+1])
		if k.Tag == mergeTag {
			merged = append(merged, v)
			continue
		}
		out.Content = append(out.Content, k, v)
	}
	for _, m := range merged {
		merge(&out, m)
	}
	return &out
}

// merge adds the keys of src, a mapping or a list of mappings, that dst
// does not have.
func merge(dst, src *yaml.Node) {
	if src.Kind == yaml.SequenceNode {
		for _, m := range src.Content {
			merge(dst, m)
		}
		return
	}
	for _, p := range pairs(src) {
		if k, _ := get(dst, p[0].Value); k == nil {
			dst.Content = append(dst.Content, p[0], p[1])
		}
	}
}
