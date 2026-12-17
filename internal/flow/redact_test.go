package flow

import "testing"

func TestRedact(t *testing.T) {
	in := map[string][]string{
		"Authorization": {"Bearer x"}, "X-Api-Key": {"k"}, "X-Goog-Api-Key": {"k"}, "Lightstep-Access-Token": {"t"},
		"X-Auth-User": {"u"}, "Cookie": {"c"}, "Session-Id": {"s"},
		":authority": {"collector:4317"}, "Content-Type": {"application/x-protobuf"}, "User-Agent": {"a", "b"},
	}
	out := Redact(in)
	for _, k := range []string{"authorization", "x-api-key", "x-goog-api-key", "lightstep-access-token", "x-auth-user", "cookie", "session-id"} {
		if out[k] != "<redacted>" {
			t.Errorf("%s: %q", k, out[k])
		}
	}
	if out[":authority"] != "collector:4317" || out["content-type"] != "application/x-protobuf" || out["user-agent"] != "a, b" {
		t.Errorf("plain headers changed: %v", out)
	}
	if Redact(nil) != nil {
		t.Error("nil")
	}
}
