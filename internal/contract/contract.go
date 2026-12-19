// Package contract checks telemetry against user-written contracts: YAML
// or JSON files with rules such as "every HTTP server span has
// http.request.method" or "http.route has at most 100 values". A contract
// is kept in source control and checked in CI against a capture bundle or
// OTLP/JSON files (see cli.go), or against a live capture through the API.
package contract

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Version is the newest contract file version this code reads.
const Version = 1

// Severity levels. A failed error rule fails the contract; a failed
// warning rule does not.
const (
	SevError   = "error"
	SevWarning = "warning"
)

// Value types that Rule.Types accepts.
var valueTypes = []string{"string", "int", "double", "bool", "array", "map", "bytes"}

// Contract is one contract file.
type Contract struct {
	Version int    `json:"version" yaml:"version"`
	Name    string `json:"name" yaml:"name"`
	Rules   []Rule `json:"rules" yaml:"rules"`
}

// Rule is one check on the items of one signal.
type Rule struct {
	Name        string       `json:"name" yaml:"name"`
	Description string       `json:"description,omitempty" yaml:"description,omitempty"`
	Signal      model.Signal `json:"signal" yaml:"signal"`
	// Severity is error (the default) or warning.
	Severity string `json:"severity,omitempty" yaml:"severity,omitempty"`
	// When selects the items that the rule checks, with capture filter
	// rules. Empty: all items of the signal.
	When []capture.Rule `json:"when,omitempty" yaml:"when,omitempty"`
	// Require lists fields that each item must have, such as
	// resource.service.name or attributes.http.request.method.
	Require []string `json:"require,omitempty" yaml:"require,omitempty"`
	// Forbid lists fields that no item can have.
	Forbid []string `json:"forbid,omitempty" yaml:"forbid,omitempty"`
	// Types maps attribute fields to their value type: string, int,
	// double, bool, array, map or bytes.
	Types map[string]string `json:"types,omitempty" yaml:"types,omitempty"`
	// Allow lists the attribute keys that items can have, as glob patterns
	// such as attributes.http.*. Only the attribute groups (resource.,
	// scope.attributes., attributes.) that have a pattern are checked.
	Allow []string `json:"allow,omitempty" yaml:"allow,omitempty"`
	// Expect lists capture filter rules that each item must match, such
	// as {field: name, op: regex, value: "^[a-z]"}.
	Expect []capture.Rule `json:"expect,omitempty" yaml:"expect,omitempty"`
	// Cardinality sets limits of distinct values.
	Cardinality []Limit `json:"cardinality,omitempty" yaml:"cardinality,omitempty"`
	// MinItems fails the rule when fewer items are selected.
	MinItems int `json:"min_items,omitempty" yaml:"min_items,omitempty"`
}

// Limit is the most distinct values that a field can have. Field
// "series" counts distinct attribute sets (resource and item attributes).
// Per, when set, counts per value of that field, such as metric.name.
type Limit struct {
	Field string `json:"field" yaml:"field"`
	Max   int    `json:"max" yaml:"max"`
	Per   string `json:"per,omitempty" yaml:"per,omitempty"`
}

// fieldSeries is the Limit field for distinct attribute sets.
const fieldSeries = "series"

// attrGroups are the field prefixes of attribute fields.
var attrGroups = []string{"resource.", "scope.attributes.", "attributes."}

// Parse reads a contract from YAML or JSON and checks it.
func Parse(data []byte) (*Contract, error) {
	var c Contract
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("contract: %w", err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate checks the contract and fills in default values.
func (c *Contract) Validate() error {
	if c.Version == 0 {
		c.Version = Version
	}
	if c.Version > Version {
		return fmt.Errorf("contract version %d is not supported (this version reads 1 to %d)", c.Version, Version)
	}
	if len(c.Rules) == 0 {
		return errors.New("contract: no rules")
	}
	names := map[string]bool{}
	for i := range c.Rules {
		r := &c.Rules[i]
		if r.Name == "" {
			r.Name = fmt.Sprintf("rule %d", i+1)
		}
		if names[r.Name] {
			return fmt.Errorf("contract: two rules are named %q", r.Name)
		}
		names[r.Name] = true
		if _, err := compile(r); err != nil {
			return fmt.Errorf("rule %q: %w", r.Name, err)
		}
	}
	return nil
}

func validateRule(r *Rule) error {
	if _, err := model.ParseSignal(string(r.Signal)); err != nil {
		return err
	}
	switch r.Severity {
	case "":
		r.Severity = SevError
	case SevError, SevWarning:
	default:
		return fmt.Errorf("severity must be error or warning, not %q", r.Severity)
	}
	if r.MinItems < 0 {
		return errors.New("min_items must not be negative")
	}
	for f, t := range r.Types {
		if attrGroup(f) == "" {
			return fmt.Errorf("types: %q is not an attribute field (resource.<key>, attributes.<key>, "+
				"scope.attributes.<key>)", f)
		}
		if !slices.Contains(valueTypes, t) {
			return fmt.Errorf("types: %q is not a type (%s)", t, strings.Join(valueTypes, ", "))
		}
	}
	for _, p := range r.Allow {
		if attrGroup(p) == "" {
			return fmt.Errorf("allow: %q is not an attribute pattern (such as attributes.http.*)", p)
		}
		if _, err := path.Match(p, ""); err != nil {
			return fmt.Errorf("allow: bad pattern %q", p)
		}
	}
	for _, l := range r.Cardinality {
		if l.Max < 1 {
			return fmt.Errorf("cardinality: max of %q must be 1 or more", l.Field)
		}
	}
	return nil
}

// attrGroup returns the attribute prefix of a field, or "".
func attrGroup(field string) string {
	for _, g := range attrGroups {
		if strings.HasPrefix(field, g) && len(field) > len(g) {
			return g
		}
	}
	return ""
}
