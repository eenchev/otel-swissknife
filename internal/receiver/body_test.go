package receiver

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The length that a client tells is only a hint: the body and the limit
// decide.
func TestReadBody(t *testing.T) {
	const limit = 100
	for name, c := range map[string]struct {
		size, length int64
		status       int
	}{
		"known length":   {80, 80, http.StatusOK},
		"no length":      {80, -1, http.StatusOK},
		"at the limit":   {limit, limit, http.StatusOK},
		"length wrong":   {80, 1 << 60, http.StatusOK},
		"length small":   {80, 1, http.StatusOK},
		"empty":          {0, 0, http.StatusOK},
		"too large":      {limit + 1, limit + 1, http.StatusRequestEntityTooLarge},
		"hides its size": {limit + 1, 1, http.StatusRequestEntityTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			body := bytes.Repeat([]byte("x"), int(c.size))
			req := httptest.NewRequest(http.MethodPost, "/", io.NopCloser(bytes.NewReader(body)))
			req.ContentLength = c.length
			data, status, err := readBody(httptest.NewRecorder(), req, "", limit)
			if status != c.status || (err == nil) != (status == http.StatusOK) {
				t.Fatalf("status %d, %v", status, err)
			}
			if err == nil && !bytes.Equal(data, body) {
				t.Errorf("%d bytes, want %d", len(data), len(body))
			}
			if cap(data) > 2*limit+2*bytes.MinRead {
				t.Errorf("room for %d bytes", cap(data))
			}
		})
	}
}
