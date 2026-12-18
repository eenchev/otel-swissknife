package model

import (
	"cmp"
	"slices"

	profilespb "go.opentelemetry.io/proto/otlp/profiles/v1development"
)

// FlameNode is one frame of a flame graph: the call path from the root
// to this frame. Self is the value of the samples that end in this frame,
// Total the value of all samples through it.
type FlameNode struct {
	Name     string
	Self     int64
	Total    int64
	Children []*FlameNode
	// index finds a child by name while the stacks are added.
	index map[string]*FlameNode
}

// FlameFrame is one node of a flat flame graph. The frames are in
// depth-first order: the parent of a frame is the last frame before it
// with a smaller depth. The root (depth 0) holds the sum of all samples.
type FlameFrame struct {
	Name  string `json:"name"`
	Depth int    `json:"depth"`
	Self  int64  `json:"self"`
	Total int64  `json:"total"`
}

// Flatten returns the tree as frames in depth-first order.
func (n *FlameNode) Flatten() []FlameFrame {
	var out []FlameFrame
	var walk func(n *FlameNode, depth int)
	walk = func(n *FlameNode, depth int) {
		out = append(out, FlameFrame{Name: n.Name, Depth: depth, Self: n.Self, Total: n.Total})
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(n, 0)
	return out
}

// child returns the child with the name, and adds it when it is missing.
func (n *FlameNode) child(name string) *FlameNode {
	if c, ok := n.index[name]; ok {
		return c
	}
	if n.index == nil {
		n.index = map[string]*FlameNode{}
	}
	c := &FlameNode{Name: name}
	n.index[name] = c
	n.Children = append(n.Children, c)
	return c
}

// MaxFlameDepth is the deepest frame of a flame graph. A deeper stack
// ends in a TruncatedFrame. The limit keeps the recursive walks of the
// tree safe from a sender that sends a stack with millions of frames.
const MaxFlameDepth = 1024

// TruncatedFrame is the last frame of a stack over MaxFlameDepth.
const TruncatedFrame = "(truncated)"

// AddStacks adds the samples of a profile to the flame graph: each
// sample goes from root (the outermost frame) to its leaf.
func (v *View) AddStacks(root *FlameNode) {
	for _, s := range v.profile.GetSamples() {
		val := sampleValue(s)
		root.Total += val
		n := root
		frames := v.frames(s)
		for i, depth := len(frames)-1, 1; i >= 0; i, depth = i-1, depth+1 {
			name := frames[i]
			if depth == MaxFlameDepth && i > 0 {
				name = TruncatedFrame
				i = 0
			}
			n = n.child(name)
			n.Total += val
		}
		if n != root {
			n.Self += val
		}
	}
}

// frames are the function names of a sample, leaf first.
func (v *View) frames(s *profilespb.Sample) []string {
	var out []string
	for _, li := range at(v.dict.GetStackTable(), s.GetStackIndex()).GetLocationIndices() {
		lines := at(v.dict.GetLocationTable(), li).GetLines()
		if len(lines) == 0 {
			lines = []*profilespb.Line{{}}
		}
		// lines[0] is the innermost (inlined) frame of the location.
		for _, ln := range lines {
			name := v.funcName(ln.GetFunctionIndex())
			if name == "" {
				name = UnknownFunction
			}
			out = append(out, name)
		}
	}
	return out
}

// Prune removes the frames with a total under min, and sorts the
// children by name, so the graph has a stable order.
func (n *FlameNode) Prune(minTotal int64) {
	n.index = nil
	n.Children = slices.DeleteFunc(n.Children, func(c *FlameNode) bool { return c.Total < minTotal })
	slices.SortFunc(n.Children, func(a, b *FlameNode) int { return cmp.Compare(a.Name, b.Name) })
	for _, c := range n.Children {
		c.Prune(minTotal)
	}
}
