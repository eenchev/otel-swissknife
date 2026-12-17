package colgen

import (
	"slices"
	"sort"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// keyEndpoint is the endpoint key of receivers and exporters.
const keyEndpoint = "endpoint"

// profileExporters are the exporter types that take profiles.
var profileExporters = []string{"otlp", "otlphttp", "nop"}

// exporterType is the Collector exporter of a destination.
func exporterType(d *config.Destination) string {
	switch {
	case d.Type == config.TypeBlackhole:
		return "nop"
	case d.Type == config.TypeKafka:
		return "kafka"
	case d.Type == config.TypeArrow:
		return "otelarrow"
	case d.LoadBalance != nil:
		return "loadbalancing"
	case d.Protocol == config.ProtocolGRPC:
		return "otlp"
	}
	return "otlphttp"
}

// exporterTakes reports whether the destination's exporter takes sig.
func exporterTakes(d *config.Destination, sig model.Signal) bool {
	return sig != model.Profiles || slices.Contains(profileExporters, exporterType(d))
}

// exporter adds the exporter of a destination and returns its id.
func (g *gen) exporter(d *config.Destination, mode string) string {
	typ := exporterType(d)
	id := typ + "/" + idName(d.Name)
	var m map[string]any
	switch typ {
	case "nop":
		m = map[string]any{}
		g.note("Destination %q is a black hole: it is the nop exporter. Use the debug exporter to see the data.",
			d.Name)
	case "kafka":
		m = kafkaExporter(d)
	case "loadbalancing":
		m = g.loadBalancing(d)
	default:
		m = g.otlpExporter(d, typ)
		g.sending(m, d, mode)
	}
	if slices.Contains(d.Signals, model.Profiles) && !slices.Contains(profileExporters, typ) {
		g.note("Destination %q gets profiles: the %s exporter has no profiles.", d.Name, typ)
	}
	g.Exporters[id] = m
	return id
}

// otlpExporter is the otlp, otlphttp or otelarrow exporter.
func (g *gen) otlpExporter(d *config.Destination, typ string) map[string]any {
	m := map[string]any{keyEndpoint: d.Endpoint}
	if typ == "otlphttp" {
		httpEndpoint(m, d)
		if d.Protocol == "http/json" {
			m["encoding"] = "json"
		}
		if tls := tlsMap(d.TLS, false); len(tls) > 0 {
			m["tls"] = tls
		}
	} else if tls := tlsMap(d.TLS, true); len(tls) > 0 {
		m["tls"] = tls
	}
	m["compression"] = compression(d.Compression)
	if h := g.headers(d); h != nil {
		m["headers"] = h
	}
	return m
}

// httpEndpoint gives the otlphttp endpoint a scheme, as the proxy does. An
// endpoint with a signal path is that signal's endpoint.
func httpEndpoint(m map[string]any, d *config.Destination) {
	ep := d.Endpoint
	if !strings.Contains(ep, "://") {
		ep = map[bool]string{true: "http://", false: "https://"}[d.TLS.Insecure] + ep
	}
	m[keyEndpoint] = ep
	for _, sig := range model.AllSignals {
		if strings.HasSuffix(strings.TrimSuffix(ep, "/"), sig.HTTPPath()) {
			delete(m, keyEndpoint)
			m[string(sig)+"_endpoint"] = ep
		}
	}
}

func compression(c string) string {
	if c == "" {
		return "none"
	}
	return c
}

// headers keeps the header names; each value is an environment variable.
func (g *gen) headers(d *config.Destination) map[string]any {
	if len(d.Headers) == 0 {
		return nil
	}
	names := make([]string, 0, len(d.Headers))
	h := map[string]any{}
	for k := range d.Headers {
		ref := envRef(d.Name, k)
		h[k] = ref
		names = append(names, ref)
	}
	sort.Strings(names)
	g.note("Destination %q sends headers: set the environment variables %s.", d.Name, strings.Join(names, ", "))
	return h
}

// sending maps the timeout, the retries and the queue. In primary mode the
// client waits for the primary destination: its exporter has no queue.
func (g *gen) sending(m map[string]any, d *config.Destination, mode string) {
	if d.Timeout > 0 {
		m["timeout"] = d.Timeout.String()
	}
	retry := map[string]any{"enabled": d.Retry.On(d.Primary)}
	if d.Retry.On(d.Primary) {
		retry["initial_interval"] = d.Retry.Initial.String()
		retry["max_interval"] = d.Retry.Max.String()
		retry["max_elapsed_time"] = d.Retry.MaxElapsed.String()
	}
	m["retry_on_failure"] = retry
	if mode == config.ModePrimary && d.Primary {
		m["sending_queue"] = map[string]any{"enabled": false}
		g.note("Destination %q is the primary: its exporter has no sending queue, thus clients get its answer.",
			d.Name)
		return
	}
	q := map[string]any{"enabled": true}
	if d.Queue.Size > 0 {
		q["queue_size"] = d.Queue.Size
	}
	if d.Queue.Workers > 0 {
		q["num_consumers"] = d.Queue.Workers
	}
	m["sending_queue"] = q
}

// kafkaExporter maps a Kafka destination.
func kafkaExporter(d *config.Destination) map[string]any {
	k := d.Kafka
	if k == nil {
		k = &config.Kafka{Brokers: strings.Split(d.Endpoint, ",")}
	}
	m := kafkaClient(k, d.Name+"_kafka")
	for _, sig := range model.StableSignals {
		if t := k.Topics.For(sig); t != "" && slices.Contains(d.Signals, sig) {
			m[string(sig)] = map[string]any{"topic": t, "encoding": k.Encoding}
		}
	}
	return m
}

// loadBalancing maps a load-balanced OTLP destination.
func (g *gen) loadBalancing(d *config.Destination) map[string]any {
	lb := d.LoadBalance
	otlp := map[string]any{"compression": compression(d.Compression)}
	if tls := tlsMap(d.TLS, true); len(tls) > 0 {
		otlp["tls"] = tls
	}
	if h := g.headers(d); h != nil {
		otlp["headers"] = h
	}
	if d.Timeout > 0 {
		otlp["timeout"] = d.Timeout.String()
	}
	m := map[string]any{"protocol": map[string]any{"otlp": otlp}}
	if lb.DNS != "" {
		host, port := splitHostPort(lb.DNS)
		dns := map[string]any{"hostname": host, "interval": lb.DNSInterval.String()}
		if port != "" {
			dns["port"] = port
		}
		m["resolver"] = map[string]any{"dns": dns}
	} else {
		m["resolver"] = map[string]any{"static": map[string]any{"hostnames": lb.Endpoints}}
	}
	switch lb.Routing {
	case "service":
		m["routing_key"] = "service"
	case "round_robin":
		g.note("Destination %q spreads requests round robin: the loadbalancing exporter routes by trace ID.", d.Name)
	}
	// With no routing_key, traces route by trace ID and metrics and logs by
	// service: the Collector refuses routing_key traceID for metrics.
	if d.Protocol != config.ProtocolGRPC {
		g.note("Destination %q load balances over HTTP: the loadbalancing exporter sends OTLP/gRPC.", d.Name)
	}
	return m
}

func splitHostPort(s string) (host, port string) {
	if i := strings.LastIndex(s, ":"); i > 0 && !strings.Contains(s[i:], "]") {
		return s[:i], s[i+1:]
	}
	return s, ""
}
