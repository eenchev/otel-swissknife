package receiver

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// The error text of a backend can have bytes that are not UTF-8: the
// client still gets the status of the backend, which tells it to retry.
func TestBackendErrorNotUTF8(t *testing.T) {
	out := &forwarder.Outcome{
		Result: flow.Result{State: flow.StateError}, HTTPStatus: http.StatusServiceUnavailable, ErrorMessage: "d\xe9sol\xe9",
	}
	for _, isJSON := range []bool{false, true} {
		w := httptest.NewRecorder()
		writeOutcome(w, isJSON, model.Traces, out)
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("json %v: status %d, want 503", isJSON, w.Code)
		}
	}
}
