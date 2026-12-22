package lint

import (
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Sections of a Collector config.
const (
	secReceivers  = "receivers"
	secProcessors = "processors"
	secExporters  = "exporters"
	secExtensions = "extensions"
	secConnectors = "connectors"
)

var sections = []string{secReceivers, secProcessors, secExporters, secExtensions, secConnectors, "service"}

var (
	componentID = regexp.MustCompile(`^[a-zA-Z][0-9a-zA-Z_]*(/[^/\s]+)?$`)
	pipelineID  = regexp.MustCompile(`^(traces|metrics|logs|profiles)(/[^/\s]+)?$`)
	// bareEnv is $VAR: the Collector no longer expands it.
	bareEnv = regexp.MustCompile(`(^|[^$])\$([A-Za-z_][A-Za-z0-9_]*)`)
)

// removed lists component types that the Collector no longer has.
var removed = map[string]map[string]string{
	secExporters: {
		"logging":       "the logging exporter was removed in Collector v0.111.0: use the debug exporter",
		"jaeger":        "the jaeger exporter was removed in Collector v0.85.0: use otlp, Jaeger accepts OTLP",
		"jaeger_thrift": "the jaeger_thrift exporter was removed in Collector v0.85.0: use otlp, Jaeger accepts OTLP",
	},
	secExtensions: {
		"memory_ballast": "the memory_ballast extension was removed in Collector v0.97.0: set GOMEMLIMIT",
	},
}

type defs map[string]map[string]*yaml.Node // section → id → key node

func (l *linter) check(root *yaml.Node) {
	d := defs{}
	for _, p := range pairs(root) {
		k, v := p[0], p[1]
		if !contains(sections, k.Value) {
			l.diag(Error, k, "unknown section %q: the sections are %s", k.Value, strings.Join(sections, ", "))
			continue
		}
		if k.Value != "service" {
			d[k.Value] = l.components(k.Value, v)
		}
	}
	l.envRefs(root)
	sk, sv := get(root, "service")
	if sk == nil {
		l.diag(Error, root, "the config has no service section: no pipeline runs")
		return
	}
	used := l.service(sk, sv, d)
	for _, sec := range []string{secReceivers, secProcessors, secExporters, secConnectors, secExtensions} {
		for id, k := range d[sec] {
			switch {
			case used[sec+":"+id]:
			case sec == secExtensions:
				l.diag(Warning, k, "extension %q is defined but service.extensions does not list it", id)
			default:
				l.diag(Warning, k, "%s %q is defined but no pipeline uses it", strings.TrimSuffix(sec, "s"), id)
			}
		}
	}
}

func (l *linter) components(sec string, v *yaml.Node) map[string]*yaml.Node {
	out := map[string]*yaml.Node{}
	if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
		return out
	}
	if v.Kind != yaml.MappingNode {
		l.diag(Error, v, "%s must be a mapping of component ids", sec)
		return out
	}
	for _, p := range pairs(v) {
		k, cfg := p[0], p[1]
		id := k.Value
		if !componentID.MatchString(id) {
			l.diag(Error, k, "%q is not a component id: use type or type/name", id)
			continue
		}
		out[id] = k
		if msg, ok := removed[sec][componentType(id)]; ok {
			l.diag(Warning, k, "%s", msg)
		}
		l.component(sec, componentType(id), k, cfg)
	}
	return out
}

func (l *linter) component(sec, typ string, k, cfg *yaml.Node) {
	switch sec + "/" + typ {
	case "exporters/otlp", "exporters/otlphttp", "exporters/otlp_grpc", "exporters/otlp_http":
		l.needEndpoint(typ, k, cfg)
	case "receivers/otlp":
		if _, p := get(cfg, "protocols"); p == nil || len(pairs(p)) == 0 {
			l.diag(Error, k, "the otlp receiver needs protocols: grpc, http or both")
		}
	case "processors/memory_limiter":
		if bk, _ := get(cfg, "ballast_size_mib"); bk != nil {
			l.diag(Warning, bk, "ballast_size_mib was removed with the memory_ballast extension: set GOMEMLIMIT")
		}
	case "processors/transform":
		l.transform(cfg)
	case "processors/filter":
		l.filter(cfg)
	}
}

func (l *linter) needEndpoint(typ string, k, cfg *yaml.Node) {
	if ek, ev := get(cfg, "endpoint"); ek != nil {
		if ev.Value == "" {
			l.diag(Error, ek, "the endpoint is empty")
		}
		return
	}
	if typ == "otlphttp" || typ == "otlp_http" {
		for _, s := range []string{"traces_endpoint", "metrics_endpoint", "logs_endpoint", "profiles_endpoint"} {
			if sk, _ := get(cfg, s); sk != nil {
				return
			}
		}
	}
	l.diag(Error, k, "the %s exporter needs an endpoint", typ)
}

// envRefs flags $VAR, which the Collector does not expand.
func (l *linter) envRefs(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode {
		if m := bareEnv.FindStringSubmatch(n.Value); m != nil {
			l.diag(Warning, n, "$%s is not expanded: use ${env:%s}", m[2], m[2])
		}
		return
	}
	for _, c := range n.Content {
		l.envRefs(c)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
