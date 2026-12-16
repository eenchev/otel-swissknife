// Package sampling simulates the tail_sampling processor of the
// OpenTelemetry Collector on captured traces: it runs the policies on each
// trace and tells which traces the Collector would keep, and why.
package sampling

import (
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Policy is one tail_sampling policy, with the Collector's YAML keys.
// Sub-policies of and, not and drop have the same shape.
type Policy struct {
	Name             string               `yaml:"name" json:"name"`
	Type             string               `yaml:"type" json:"type"`
	Latency          *LatencyCfg          `yaml:"latency" json:"latency,omitempty"`
	NumericAttribute *NumericAttributeCfg `yaml:"numeric_attribute" json:"numeric_attribute,omitempty"`
	Probabilistic    *ProbabilisticCfg    `yaml:"probabilistic" json:"probabilistic,omitempty"`
	StatusCode       *StatusCodeCfg       `yaml:"status_code" json:"status_code,omitempty"`
	StringAttribute  *StringAttributeCfg  `yaml:"string_attribute" json:"string_attribute,omitempty"`
	BooleanAttribute *BooleanAttributeCfg `yaml:"boolean_attribute" json:"boolean_attribute,omitempty"`
	SpanCount        *SpanCountCfg        `yaml:"span_count" json:"span_count,omitempty"`
	TraceState       *TraceStateCfg       `yaml:"trace_state" json:"trace_state,omitempty"`
	OTTLCondition    *OTTLConditionCfg    `yaml:"ottl_condition" json:"ottl_condition,omitempty"`
	And              *SubPolicies         `yaml:"and" json:"and,omitempty"`
	Drop             *SubPolicies         `yaml:"drop" json:"drop,omitempty"`
	Not              *NotCfg              `yaml:"not" json:"not,omitempty"`
	Unsupported      map[string]any       `yaml:",inline" json:"-"`
	compiled         evaluator
}

// LatencyCfg samples traces that last at least ThresholdMs.
type LatencyCfg struct {
	ThresholdMs      int64 `yaml:"threshold_ms" json:"threshold_ms"`
	UpperThresholdMs int64 `yaml:"upper_threshold_ms" json:"upper_threshold_ms,omitempty"`
}

// NumericAttributeCfg samples traces with a number attribute in a range.
type NumericAttributeCfg struct {
	Key         string   `yaml:"key" json:"key"`
	MinValue    *float64 `yaml:"min_value" json:"min_value,omitempty"`
	MaxValue    *float64 `yaml:"max_value" json:"max_value,omitempty"`
	InvertMatch bool     `yaml:"invert_match" json:"invert_match,omitempty"`
}

// ProbabilisticCfg samples a percentage of traces by trace ID hash.
type ProbabilisticCfg struct {
	HashSalt           string  `yaml:"hash_salt" json:"hash_salt,omitempty"`
	SamplingPercentage float64 `yaml:"sampling_percentage" json:"sampling_percentage"`
}

// StatusCodeCfg samples traces with a span status in the list.
type StatusCodeCfg struct {
	StatusCodes []string `yaml:"status_codes" json:"status_codes"`
}

// StringAttributeCfg samples traces with a string attribute value in the
// list, or that matches one of the regular expressions.
type StringAttributeCfg struct {
	Key                  string   `yaml:"key" json:"key"`
	Values               []string `yaml:"values" json:"values"`
	EnabledRegexMatching bool     `yaml:"enabled_regex_matching" json:"enabled_regex_matching,omitempty"`
	CacheMaxSize         int      `yaml:"cache_max_size" json:"cache_max_size,omitempty"`
	InvertMatch          bool     `yaml:"invert_match" json:"invert_match,omitempty"`
}

// BooleanAttributeCfg samples traces with a bool attribute of Value.
type BooleanAttributeCfg struct {
	Key         string `yaml:"key" json:"key"`
	Value       bool   `yaml:"value" json:"value"`
	InvertMatch bool   `yaml:"invert_match" json:"invert_match,omitempty"`
}

// SpanCountCfg samples traces with MinSpans to MaxSpans spans.
type SpanCountCfg struct {
	MinSpans int `yaml:"min_spans" json:"min_spans"`
	MaxSpans int `yaml:"max_spans" json:"max_spans,omitempty"`
}

// TraceStateCfg samples traces with a W3C trace state value in the list.
type TraceStateCfg struct {
	Key    string   `yaml:"key" json:"key"`
	Values []string `yaml:"values" json:"values"`
}

// OTTLConditionCfg samples traces where a span or span event matches.
type OTTLConditionCfg struct {
	ErrorMode string   `yaml:"error_mode" json:"error_mode,omitempty"`
	Span      []string `yaml:"span" json:"span,omitempty"`
	SpanEvent []string `yaml:"spanevent" json:"spanevent,omitempty"`
}

// SubPolicies holds the sub-policies of and and drop.
type SubPolicies struct {
	AndSubPolicy  []*Policy `yaml:"and_sub_policy" json:"and_sub_policy,omitempty"`
	DropSubPolicy []*Policy `yaml:"drop_sub_policy" json:"drop_sub_policy,omitempty"`
}

// NotCfg holds the one sub-policy of not.
type NotCfg struct {
	NotSubPolicy *Policy `yaml:"not_sub_policy" json:"not_sub_policy"`
}

// Parse reads policies from YAML: a whole Collector config (the first
// tail_sampling processor), the body of the processor (with policies:), or
// a list of policies. It compiles every policy.
func Parse(text string) ([]*Policy, error) {
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(text), &root); err != nil {
		return nil, fmt.Errorf("invalid YAML: %w", err)
	}
	if len(root.Content) == 0 {
		return nil, errors.New("no policies: paste a tail_sampling config or a list of policies")
	}
	node, err := policiesNode(root.Content[0])
	if err != nil {
		return nil, err
	}
	var ps []*Policy
	if err := node.Decode(&ps); err != nil {
		return nil, fmt.Errorf("policies: %w", err)
	}
	if len(ps) == 0 {
		return nil, errors.New("the policy list is empty")
	}
	for i, p := range ps {
		if p == nil {
			return nil, fmt.Errorf("policy %d is empty", i+1)
		}
		if err := p.compile(); err != nil {
			return nil, fmt.Errorf("policy %q: %w", p.Name, err)
		}
	}
	return ps, nil
}

// policiesNode finds the policy list in n.
func policiesNode(n *yaml.Node) (*yaml.Node, error) {
	if n.Kind == yaml.SequenceNode {
		return n, nil
	}
	if n.Kind != yaml.MappingNode {
		return nil, errors.New("expected a mapping or a list of policies")
	}
	if p := child(n, "policies"); p != nil {
		return p, nil
	}
	procs := child(n, "processors")
	if procs == nil || procs.Kind != yaml.MappingNode {
		return nil, errors.New("no policies: the YAML has neither policies nor processors")
	}
	for i := 0; i+1 < len(procs.Content); i += 2 {
		k := procs.Content[i].Value
		if k == "tail_sampling" || strings.HasPrefix(k, "tail_sampling/") {
			if p := child(procs.Content[i+1], "policies"); p != nil {
				return p, nil
			}
		}
	}
	return nil, errors.New("no tail_sampling processor with policies in processors")
}

func child(n *yaml.Node, key string) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// PolicyMaps reads policies from YAML in the same forms as Parse, and
// returns them as plain maps for the config.
func PolicyMaps(text string) ([]map[string]any, error) {
	if _, err := Parse(text); err != nil {
		return nil, err
	}
	var root yaml.Node
	_ = yaml.Unmarshal([]byte(text), &root) // Parse checked it
	node, _ := policiesNode(root.Content[0])
	var out []map[string]any
	if err := node.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}
