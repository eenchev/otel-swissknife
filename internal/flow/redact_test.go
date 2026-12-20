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

func TestRedactValues(t *testing.T) {
	in := map[string][]string{
		"X-Custom":      {"Bearer abc"},
		"X-Dsn-Like":    {"https://key123@ingest.example.com/1"},
		"X-Opaque":      {"9f8e7d6c5b4a39281706f5e4d3c2b1a0"},
		"Uptrace-Dsn":   {"x"},
		"X-Scope-OrgID": {"tenant-a"},
		"X-Long-Word":   {"averyveryverylongwordwithoutdigits"},
		"Traceparent":   {"00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"},
	}
	out := Redact(in)
	for _, k := range []string{"x-custom", "x-dsn-like", "x-opaque", "uptrace-dsn"} {
		if out[k] != RedactedValue {
			t.Errorf("%s: %q", k, out[k])
		}
	}
	for _, k := range []string{"x-scope-orgid", "x-long-word", "traceparent"} {
		if out[k] == RedactedValue {
			t.Errorf("%s was redacted", k)
		}
	}
}
