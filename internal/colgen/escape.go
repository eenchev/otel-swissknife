package colgen

import (
	"regexp"
	"strings"
)

// envRefOnly matches a value that is only a placeholder of envRef.
var envRefOnly = regexp.MustCompile(`^\$\{env:[0-9A-Z_]+\}$`)

// escaped is a copy of a config value with each "$" of its texts written as
// "$$". The proxy has its references resolved already, but the Collector
// expands ${...} and reads "$$" as "$": without this, a statement with the
// group ${1} does not load. The placeholders of envRef stay.
func escaped(v any) any {
	switch x := v.(type) {
	case string:
		if envRefOnly.MatchString(x) {
			return x
		}
		return strings.ReplaceAll(x, "$", "$$")
	case []string:
		return each(x)
	case []any:
		return each(x)
	case []map[string]any:
		return each(x)
	case map[string]any:
		return escapedMap(x)
	}
	return v
}

func each[T any](in []T) []any {
	out := make([]any, len(in))
	for i, e := range in {
		out[i] = escaped(e)
	}
	return out
}

func escapedMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = escaped(v)
	}
	return out
}
