package contract

import (
	"encoding/json"
	"fmt"
	"os"
)

// Baseline has the known problems of an earlier check: the JSON output
// of `contract check -format json`. A check with the baseline fails only
// for new problems. A problem is a check and a field of a rule of a
// contract, so a known problem stays known also when its count changes.
type Baseline struct {
	rules map[string]map[string]bool // contract and rule name -> problem keys
}

// NewBaseline makes a baseline of results.
func NewBaseline(results []Result) *Baseline {
	b := &Baseline{rules: map[string]map[string]bool{}}
	for _, r := range results {
		for _, rr := range r.Rules {
			k := r.Contract + "\x00" + rr.Name
			for _, p := range rr.Problems {
				if b.rules[k] == nil {
					b.rules[k] = map[string]bool{}
				}
				b.rules[k][problemKey(p.Violation)] = true
			}
		}
	}
	return b
}

// ReadBaseline reads a baseline file.
func ReadBaseline(path string) (*Baseline, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var results []Result
	if err := json.Unmarshal(data, &results); err != nil {
		return nil, fmt.Errorf("baseline %s: not the JSON output of a contract check: %w", path, err)
	}
	return NewBaseline(results), nil
}

func (b *Baseline) forRule(contract, rule string) map[string]bool {
	if b == nil {
		return nil
	}
	return b.rules[contract+"\x00"+rule]
}
