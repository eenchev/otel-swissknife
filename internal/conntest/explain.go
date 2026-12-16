package conntest

import "strings"

// explanations map error text to the usual cause and the fix, in order.
const noAnswer = "There was no answer in time. " +
	"A firewall, a network policy, or a wrong address can block the connection."

var explanations = []struct{ match, hint string }{
	{"no such host", "The DNS name does not resolve. Check the spelling, the DNS search domain, " +
		"or use the full name (for example collector.observability.svc.cluster.local)."},
	{"connection refused", "Nothing listens on this address. Check the host and the port " +
		"(OTLP/gRPC is usually 4317, OTLP/HTTP 4318) and that the backend runs."},
	{"i/o timeout", noAnswer},
	{"deadline exceeded", noAnswer},
	{"network is unreachable", "There is no route to this address. Check the address and the network."},
	{"first record does not look like a tls handshake", "The server uses plaintext, not TLS. " +
		"Use http:// (OTLP/HTTP) or set tls.insecure: true (gRPC)."},
	{"signed by unknown authority", "The proxy does not trust the CA that signed the server certificate. " +
		"Set tls.ca_file to that CA (PEM). Use insecure_skip_verify only for tests."},
	{"certificate is valid for", "The server certificate is not for this host name. " +
		"Use a name from the certificate (see the chain) in the endpoint, or get a certificate for this name."},
	{"not valid for any names", "The server certificate has no names. " +
		"Use a certificate with a DNS name (SAN) for this host."},
	{"cannot validate certificate for", "The certificate has no IP SAN for this IP address. " +
		"Use the DNS name of the server."},
	{"certificate has expired", "The server certificate has expired or is not valid yet. Renew it, or check the clock."},
	{"certificate required", "The server requires a client certificate (mTLS). Set tls.cert_file and tls.key_file."},
	{"bad certificate", "The server did not accept the client certificate (mTLS). " +
		"Use a certificate that a CA trusted by the server signed, and check that it is a client certificate."},
	{"unknown certificate authority", "The server does not trust the CA of the client certificate (mTLS)."},
	{"handshake failure", "The TLS handshake failed: the server and the proxy have no common TLS version or cipher, " +
		"or the server requires a client certificate."},
	{"server preface", "The server does not speak gRPC on this port. It can be OTLP/HTTP (usually 4318), or it uses TLS " +
		"while the destination uses plaintext (or the other way)."},
	{"frame too large", "The server does not speak HTTP/2 here: " +
		"it can be an OTLP/HTTP port, or a TLS port used as plaintext."},
	{"malformed http response", "The server answered in an other protocol. Check the port and the TLS setting."},
	{"sasl", "Kafka did not accept the SASL credentials. Check sasl.mechanism, sasl.username and sasl.password."},
	{"unknown_topic_or_partition", "The topic does not exist, and the broker does not make it automatically."},
	{"topic_authorization_failed", "The Kafka user has no access to this topic. Check the ACLs."},
	{"eof", "The server closed the connection. A TLS or protocol mismatch, or a proxy in between, can cause this."},
}

// Explain returns the usual cause and fix of an error, or "".
func Explain(err string) string {
	e := strings.ToLower(err)
	for _, x := range explanations {
		if strings.Contains(e, x.match) {
			return x.hint
		}
	}
	return ""
}
