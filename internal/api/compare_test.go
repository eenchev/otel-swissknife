package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Only one comparison runs at a time.
func TestCompareOneAtATime(t *testing.T) {
	s := &Server{}
	s.comparing.Store(true)
	_, err := s.compare(httptest.NewRequest(http.MethodPost, "/api/v1/compare", strings.NewReader("{}")))
	var he httpError
	if !errors.As(err, &he) || he.code != http.StatusConflict {
		t.Errorf("busy: %v", err)
	}
}
