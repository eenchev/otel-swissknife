package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

func TestHealth(t *testing.T) {
	core := &app.Core{P: &pipeline.Pipeline{}, Version: "1.2.3", Revision: "abc"}
	h := (&Server{Core: core}).Handler()
	get := func() (a healthAnswer) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/health", http.NoBody))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := get()
	if !a.Ready || a.Version != "1.2.3" || a.Role != "standalone" || a.HeapBytes == 0 || a.Goroutines == 0 ||
		a.Started.IsZero() {
		t.Errorf("health = %+v", a)
	}
	core.SetDraining()
	if a = get(); a.Ready || a.Reason != "shutting down" {
		t.Errorf("health of a process that stops = %+v", a)
	}
}
