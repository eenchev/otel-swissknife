package objstore_test

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// A read is one request: with two (HEAD, then GET), each read has two times
// the latency of the bucket, and fails when a lease changes between them.
func TestS3GetIsOneRequest(t *testing.T) {
	backend := s3mem.New()
	if err := backend.CreateBucket("bucket"); err != nil {
		t.Fatal(err)
	}
	var n atomic.Int32
	h := gofakes3.New(backend).Server()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	st, err := objstore.NewS3(storage.S3Config{
		Endpoint: srv.URL, Bucket: "bucket", AccessKey: "k", SecretKey: "s", PathStyle: true, Region: "us-east-1",
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	put, err := st.Create(t.Context(), "a", []byte("data"))
	if err != nil {
		t.Fatal(err)
	}
	n.Store(0)
	data, o, err := st.Get(t.Context(), "a", 100)
	if err != nil || string(data) != "data" || o.Size != 4 || o.ETag != put.ETag || o.Modified.IsZero() {
		t.Fatalf("got %q %+v, %v; want the object of %+v", data, o, err, put)
	}
	if n.Load() != 1 {
		t.Errorf("%d requests for one read, want 1", n.Load())
	}
}
