package colgen

import (
	"strings"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

func on(l config.Listener) bool { return !bool(l.Disabled) && l.Listen != "" }

// receivers maps the proxy's listeners to Collector receivers.
func (g *gen) receivers(r *config.Receivers) {
	g.securityNote(r)
	protocols := map[string]any{}
	if on(r.GRPC) {
		protocols["grpc"] = grpcServer(r.GRPC)
	}
	if on(r.HTTP) {
		http := map[string]any{keyEndpoint: r.HTTP.Listen}
		if r.HTTP.MaxRequestSize > 0 {
			http["max_request_body_size"] = int64(r.HTTP.MaxRequestSize)
		}
		protocols["http"] = http
		g.note("The proxy also takes Zipkin, Jaeger Thrift/HTTP and Prometheus remote write on its OTLP/HTTP " +
			"port. If clients send them, add the zipkin, jaeger and prometheusremotewrite receivers on their own ports.")
	}
	if len(protocols) > 0 {
		g.Receivers["otlp"] = map[string]any{"protocols": protocols}
		g.recvSignals["otlp"] = model.AllSignals
	}
	if on(r.Arrow) {
		g.Receivers["otelarrow"] = map[string]any{"protocols": map[string]any{"grpc": grpcServer(r.Arrow)}}
		g.recvSignals["otelarrow"] = model.StableSignals
	}
	jaeger := map[string]any{}
	if on(r.JaegerCompact) {
		jaeger["thrift_compact"] = map[string]any{keyEndpoint: r.JaegerCompact.Listen}
	}
	if on(r.JaegerBinary) {
		jaeger["thrift_binary"] = map[string]any{keyEndpoint: r.JaegerBinary.Listen}
	}
	if len(jaeger) > 0 {
		g.Receivers["jaeger"] = map[string]any{"protocols": jaeger}
		g.recvSignals["jaeger"] = []model.Signal{model.Traces}
	}
	if k := r.Kafka; k != nil && !k.Disabled {
		g.kafkaReceiver(k)
	}
}

// securityNote tells which receivers lose their TLS, tokens or CORS: the
// Collector config must not look as safe as the proxy when it is not.
func (g *gen) securityNote(r *config.Receivers) {
	var names []string
	for _, x := range []struct {
		name string
		l    config.Listener
	}{{"grpc", r.GRPC}, {"http", r.HTTP}, {"arrow", r.Arrow}} {
		if on(x.l) && (x.l.TLS != nil || len(x.l.Tokens) > 0 || x.l.CORS != nil) {
			names = append(names, x.name)
		}
	}
	if len(names) > 0 {
		g.note("The TLS, bearer token and CORS settings of these receivers are not in the config: %s. Without them, "+
			"each client can send. Add tls, cors, and auth with the bearertokenauth extension.", strings.Join(names, ", "))
	}
}

func grpcServer(l config.Listener) map[string]any {
	m := map[string]any{keyEndpoint: l.Listen}
	if l.MaxRequestSize > 0 {
		m["max_recv_msg_size_mib"] = int64((l.MaxRequestSize + 1<<20 - 1) >> 20) // rounded up
	}
	return m
}

// kafkaReceiver maps the Kafka consumer. A topic for all signals is read
// once per signal; a regex topic is kept as it is.
func (g *gen) kafkaReceiver(k *config.KafkaReceiver) {
	m := kafkaClient(&k.Kafka, "kafka_receiver")
	m["group_id"] = k.GroupID
	m["initial_offset"] = k.InitialOffset
	var sigs []model.Signal
	for _, sig := range model.StableSignals {
		topic := k.Topics.For(sig)
		if k.Topics.All != "" {
			topic = k.Topics.All
		}
		if topic == "" {
			continue
		}
		m[string(sig)] = map[string]any{"topics": []string{topic}, "encoding": k.Encoding}
		sigs = append(sigs, sig)
	}
	if hasRegex(k.Topics) {
		g.note("A Kafka topic that starts with ^ is a regex. Make sure that your Collector version reads regex topics.")
	}
	if k.Topics.All != "" {
		g.note("The Kafka receiver reads topic %q for each signal: the proxy finds the signal in each message, "+
			"the Collector does not. Use one topic per signal.", k.Topics.All)
	}
	g.Receivers["kafka"] = m
	g.recvSignals["kafka"] = sigs
}

// kafkaClient is the brokers, TLS and SASL part of the Kafka receiver and
// exporter. The SASL password is an environment variable.
func kafkaClient(k *config.Kafka, envPrefix string) map[string]any {
	m := map[string]any{"brokers": k.Brokers}
	if k.ClientID != "" {
		m["client_id"] = k.ClientID
	}
	if k.TLS != nil {
		m["tls"] = tlsMap(*k.TLS, false)
	}
	if s := k.SASL; s != nil {
		m["auth"] = map[string]any{"sasl": map[string]any{
			"mechanism": s.Mechanism, "username": s.Username, "password": envRef(envPrefix, "password"),
		}}
	}
	return m
}

// tlsMap is a Collector TLS client block. withInsecure adds insecure: true
// for plaintext gRPC.
func tlsMap(t config.TLS, withInsecure bool) map[string]any {
	m := map[string]any{}
	if t.Insecure && withInsecure {
		m["insecure"] = true
	}
	for k, v := range map[string]string{"ca_file": t.CAFile, "cert_file": t.CertFile, "key_file": t.KeyFile} {
		if v != "" {
			m[k] = v
		}
	}
	if t.InsecureSkipVerify {
		m["insecure_skip_verify"] = true
	}
	return m
}

func hasRegex(t config.KafkaTopics) bool {
	for _, s := range []string{t.Traces, t.Metrics, t.Logs, t.All} {
		if strings.HasPrefix(s, "^") {
			return true
		}
	}
	return false
}
