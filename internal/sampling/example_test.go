package sampling

import (
	"os"
	"testing"
)

// The example in examples/tail-sampling parses.
func TestExample(t *testing.T) {
	b, err := os.ReadFile("../../examples/tail-sampling/policies.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if ps, err := Parse(string(b)); err != nil || len(ps) != 4 {
		t.Fatalf("%d policies, %v", len(ps), err)
	}
}
