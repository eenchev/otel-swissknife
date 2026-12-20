package otlpgen

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestSendsEverySignalOverHTTP(t *testing.T) {
	var mu sync.Mutex
	paths := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths[r.URL.Path]++
		mu.Unlock()
	}))
	defer srv.Close()
	var out bytes.Buffer
	err := run(context.Background(), []string{
		"-protocol", "http", "-endpoint", srv.URL, "-rate", "50", "-duration", "300ms",
		"-signals", "traces,metrics,logs,profiles",
	}, &out)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range []string{"/v1/traces", "/v1/metrics", "/v1/logs", "/v1development/profiles"} {
		if paths[p] == 0 {
			t.Errorf("nothing sent to %s (%v)", p, paths)
		}
	}
	if !strings.Contains(out.String(), "done:") {
		t.Errorf("output %q", out.String())
	}
}

func TestBadArguments(t *testing.T) {
	var out bytes.Buffer
	for _, args := range [][]string{{"-protocol", "udp"}, {"-rate", "0"}, {"-nope"}} {
		if Main(args, &out) == 0 {
			t.Errorf("%v accepted", args)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	out.Reset()
	if err := run(context.Background(), []string{
		"-protocol", "http", "-endpoint", srv.URL, "-rate", "20", "-duration", "150ms", "-signals", "logs,nope",
	}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "HTTP 503") || !strings.Contains(out.String(), `unknown signal "nope"`) {
		t.Errorf("output %q", out.String())
	}
}
