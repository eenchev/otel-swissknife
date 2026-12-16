package checks

// Semantic-convention data the checks use: a short list of the most used
// stable attributes and their types, and renamed attributes. It is not
// the whole registry; unknown attributes are only checked for naming.

// Value types as OTLP AnyValue kinds.
const (
	tString = "string"
	tInt    = "int"
	tDouble = "double"
	tBool   = "bool"
)

var attrTypes = map[string]string{
	"service.name": tString, "service.version": tString, "service.namespace": tString,
	"service.instance.id": tString, "deployment.environment.name": tString,
	"telemetry.sdk.name": tString, "telemetry.sdk.language": tString, "telemetry.sdk.version": tString,
	"host.name": tString, "host.id": tString, "os.type": tString, "process.pid": tInt,
	"container.id": tString, "cloud.provider": tString, "cloud.region": tString,
	"k8s.namespace.name": tString, "k8s.pod.name": tString, "k8s.pod.uid": tString,
	"k8s.node.name": tString, "k8s.deployment.name": tString,
	"http.request.method": tString, "http.response.status_code": tInt, "http.route": tString,
	"http.request.body.size": tInt, "http.response.body.size": tInt,
	"url.full": tString, "url.path": tString, "url.query": tString, "url.scheme": tString,
	"server.address": tString, "server.port": tInt, "client.address": tString, "client.port": tInt,
	"network.peer.address": tString, "network.peer.port": tInt, "network.protocol.version": tString,
	"user_agent.original": tString, "error.type": tString,
	"exception.type": tString, "exception.message": tString, "exception.stacktrace": tString,
	"db.system.name": tString, "db.namespace": tString, "db.operation.name": tString,
	"db.query.text": tString, "db.collection.name": tString,
	"rpc.system": tString, "rpc.service": tString, "rpc.method": tString,
	"messaging.system": tString, "messaging.destination.name": tString,
	"messaging.operation.name": tString, "messaging.batch.message_count": tInt,
	"code.function.name": tString, "code.file.path": tString, "code.line.number": tInt,
	"thread.id": tInt, "thread.name": tString,
}

// renamed maps deprecated attribute names to their replacement.
var renamed = map[string]string{
	"http.method":                  "http.request.method",
	"http.status_code":             "http.response.status_code",
	"http.url":                     "url.full",
	"http.scheme":                  "url.scheme",
	"http.target":                  "url.path and url.query",
	"http.user_agent":              "user_agent.original",
	"http.client_ip":               "client.address",
	"http.request_content_length":  "http.request.body.size",
	"http.response_content_length": "http.response.body.size",
	"net.peer.name":                "server.address",
	"net.peer.port":                "server.port",
	"net.host.name":                "server.address",
	"net.host.port":                "server.port",
	"net.sock.peer.addr":           "network.peer.address",
	"net.sock.peer.port":           "network.peer.port",
	"net.protocol.version":         "network.protocol.version",
	"db.statement":                 "db.query.text",
	"db.system":                    "db.system.name",
	"db.name":                      "db.namespace",
	"db.operation":                 "db.operation.name",
	"messaging.destination":        "messaging.destination.name",
	"deployment.environment":       "deployment.environment.name",
	"code.function":                "code.function.name",
	"code.lineno":                  "code.line.number",
	"code.filepath":                "code.file.path",
}

// goodAttrName reports whether k follows the naming rules: lower case,
// dot-separated namespaces, snake_case parts (a-z, 0-9, _), starting
// with a letter.
func goodAttrName(k string) bool {
	if k == "" || k[0] < 'a' || k[0] > 'z' || k[len(k)-1] == '.' {
		return false
	}
	prevDot := false
	for i := range len(k) {
		c := k[i]
		switch {
		case c == '.':
			if prevDot {
				return false
			}
			prevDot = true
			continue
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_':
		default:
			return false
		}
		prevDot = false
	}
	return true
}

// goodMetricName is the API's instrument name syntax: a letter, then up
// to 254 of letters, digits, _ . - /.
func goodMetricName(n string) bool {
	if n == "" || len(n) > 255 || !isLetter(n[0]) {
		return false
	}
	for i := 1; i < len(n); i++ {
		c := n[i]
		if !isLetter(c) && (c < '0' || c > '9') && c != '_' && c != '.' && c != '-' && c != '/' {
			return false
		}
	}
	return true
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
