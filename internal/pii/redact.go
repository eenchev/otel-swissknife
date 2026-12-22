package pii

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Mask is the text that replaces a redacted value.
const Mask = "***"

// Target names the values to redact: one row of a report.
type Target struct {
	Signal model.Signal `json:"signal"`
	Where  string       `json:"where"`
	Key    string       `json:"key"`
	Kind   string       `json:"kind"`
}

// Step returns the OTTL transform step that redacts the target's values
// in the forwarded data. A secret key gets the mask as its whole value;
// other kinds replace only the matched text.
func Step(t Target) (config.Processor, error) {
	ctx, path, err := place(t)
	if err != nil {
		return config.Processor{}, err
	}
	var stmt string
	if t.Kind == SecretKey {
		stmt = fmt.Sprintf("set(%s, %s) where %s != nil", path, strconv.Quote(Mask), path)
	} else {
		d := detectorOf(t.Kind)
		if d == nil {
			return config.Processor{}, fmt.Errorf("unknown kind %q", t.Kind)
		}
		stmt = fmt.Sprintf("replace_pattern(%s, %s, %s)", path, strconv.Quote(d.pattern), strconv.Quote(Mask))
	}
	name := "redact " + t.Kind + " in " + t.Where
	if t.Key != "" {
		name += " " + t.Key
	}
	return config.Processor{
		Name: name, Type: "transform", Signal: string(t.Signal), Context: ctx, Statements: []string{stmt},
	}, nil
}

func detectorOf(kind string) *detector {
	for _, d := range detectors {
		if d.kind == kind {
			return d
		}
	}
	return nil
}

// place gives the OTTL context and path of a target.
func place(t Target) (ctx, path string, err error) {
	attr := func(prefix string) string { return prefix + ".attributes[" + strconv.Quote(t.Key) + "]" }
	if t.Where != WhereLogBody && t.Key == "" {
		return "", "", errors.New("the key is empty")
	}
	switch {
	case t.Signal == model.Profiles:
		return "", "", errors.New("processors do not support profiles: the proxy cannot redact them")
	case t.Where == WhereResource:
		return "resource", attr("resource"), nil
	case t.Where == WhereSpan && t.Signal == model.Traces:
		return "span", attr("span"), nil
	case t.Where == WhereDataPoint && t.Signal == model.Metrics:
		return "datapoint", attr("datapoint"), nil
	case t.Where == WhereLog && t.Signal == model.Logs:
		return "log", attr("log"), nil
	case t.Where == WhereLogBody && t.Signal == model.Logs:
		return "log", "log.body", nil
	}
	return "", "", fmt.Errorf("cannot redact %q for %s", t.Where, t.Signal)
}

// AddStep returns the step that redacts t, and cfgs with the step at the
// end. added is false when cfgs already has a step with its name.
func AddStep(cfgs []config.Processor, t Target) (step config.Processor, out []config.Processor, added bool, err error) {
	if step, err = Step(t); err != nil || HasStep(cfgs, step.Name) {
		return step, cfgs, false, err
	}
	return step, append(slices.Clone(cfgs), step), true, nil
}

// HasStep reports whether a chain already has the step, by name.
func HasStep(cfgs []config.Processor, name string) bool {
	for _, c := range cfgs {
		if strings.EqualFold(c.Name, name) {
			return true
		}
	}
	return false
}
