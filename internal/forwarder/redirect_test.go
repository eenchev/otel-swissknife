package forwarder

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
)

// A redirect to a login page is an error: a GET of the page would lose the
// data and look like a success. A redirect that keeps the POST is followed.
func TestRedirect(t *testing.T) {
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/v1/traces":
			http.Redirect(w, r, "/page", http.StatusFound)
		case "/moved/v1/traces":
			http.Redirect(w, r, "/new", http.StatusTemporaryRedirect)
		case "/new":
			if r.Method == http.MethodPost {
				posts++
			}
		}
	}))
	defer srv.Close()
	send := func(path string) Outcome {
		cfg := config.Destination{
			Name: "d", Endpoint: srv.URL + path, Protocol: "http/protobuf", Timeout: config.Duration(time.Second),
		}
		if err := cfg.Normalize(); err != nil {
			t.Fatal(err)
		}
		s, err := newHTTPSender(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.close() }()
		return s.send(t.Context(), tracesPayload(1))
	}
	if out := send("/login"); out.State != flow.StateError || !strings.Contains(out.Error, "HTTP 302: redirect to /page") {
		t.Errorf("login page: %+v", out)
	}
	if out := send("/moved"); out.State != flow.StateOK || posts != 1 {
		t.Errorf("moved: %+v, %d posts", out, posts)
	}
}

// A long error text is cut between two characters.
func TestLongErrorCut(t *testing.T) {
	if got := httpErrorMessage([]byte("a"+strings.Repeat("é", 300)), ""); strings.ToValidUTF8(got, "?") != got {
		t.Errorf("bad UTF-8: %q", got)
	}
}
