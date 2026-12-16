package lint

import (
	"strings"

	"go.yaml.in/yaml/v3"
)

// service checks the pipelines and the extensions and returns the
// components they use, as "section:id".
func (l *linter) service(sk, sv *yaml.Node, d defs) map[string]bool {
	used := map[string]bool{}
	for _, p := range pairs(sv) {
		switch p[0].Value {
		case secExtensions:
			l.refs(p[1], secExtensions, d, used, "extension")
		case "pipelines", "telemetry":
		default:
			l.diag(Error, p[0], "unknown service key %q: use extensions, pipelines or telemetry", p[0].Value)
		}
	}
	l.telemetry(sv)
	pk, pv := get(sv, "pipelines")
	if pk == nil || len(pairs(pv)) == 0 {
		l.diag(Error, sk, "the service has no pipelines")
		return used
	}
	for _, p := range pairs(pv) {
		if !pipelineID.MatchString(p[0].Value) {
			l.diag(Error, p[0], "%q is not a pipeline id: use traces, metrics, logs or profiles, with an optional /name",
				p[0].Value)
			continue
		}
		l.pipeline(p[0], p[1], d, used)
	}
	return used
}

func (l *linter) pipeline(k, v *yaml.Node, d defs, used map[string]bool) {
	for _, role := range []string{secReceivers, secExporters} {
		rk, rv := get(v, role)
		if rk == nil || len(rv.Content) == 0 {
			l.diag(Error, k, "pipeline %q needs %s", k.Value, role)
		}
	}
	for _, p := range pairs(v) {
		switch p[0].Value {
		case secReceivers, secExporters:
			l.refs(p[1], p[0].Value, d, used, strings.TrimSuffix(p[0].Value, "s"))
		case secProcessors:
			l.refs(p[1], secProcessors, d, used, "processor")
		default:
			l.diag(Error, p[0], "unknown pipeline key %q: use receivers, processors and exporters", p[0].Value)
		}
	}
}

// refs checks a list of component ids. A connector can be a receiver or
// an exporter.
func (l *linter) refs(list *yaml.Node, sec string, d defs, used map[string]bool, what string) {
	if list.Kind != yaml.SequenceNode {
		l.diag(Error, list, "the %ss must be a list", what)
		return
	}
	seen := map[string]bool{}
	for _, n := range list.Content {
		id := n.Value
		switch {
		case seen[id]:
			l.diag(Error, n, "%s %q is in the list two times", what, id)
		case d[sec][id] != nil:
			used[sec+":"+id] = true
		case sec != secProcessors && sec != secExtensions && d[secConnectors][id] != nil:
			used["connectors:"+id] = true
		default:
			l.diag(Error, n, "%s %q is not defined in %s", what, id, sec)
		}
		seen[id] = true
	}
}

func (l *linter) telemetry(sv *yaml.Node) {
	_, t := get(sv, "telemetry")
	_, m := get(t, "metrics")
	if ak, _ := get(m, "address"); ak != nil {
		l.diag(Warning, ak, "service.telemetry.metrics.address is deprecated: use readers with a pull exporter "+
			"(prometheus host and port)")
	}
}
