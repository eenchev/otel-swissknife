package e2e

import (
	"bytes"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/klauspost/compress/s2"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/compression"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

type batchesPage struct {
	Batches []struct {
		ID         uint64   `json:"id"`
		Requests   int      `json:"requests"`
		Items      int      `json:"items"`
		RequestIDs []uint64 `json:"request_ids"`
		Result     struct {
			State string `json:"state"`
		} `json:"result"`
	} `json:"batches"`
}

// Each compression works over gRPC and HTTP, and batching joins two
// requests into one. Every captured item shows the batch it went in and
// each backend's answer to that batch.
func TestCompressionAndBatching(t *testing.T) {
	backend := start(t, "async")
	batch := &config.Batch{MaxItems: 4, Timeout: config.Duration(time.Minute)}
	dests := make([]config.Destination, 0, 6)
	for _, c := range []string{"gzip", "zstd", "snappy"} {
		g := grpcDest("grpc-"+c, backend.grpcAddr)
		g.Primary, g.Compression, g.Batch = false, c, batch
		h := httpDest("http-"+c, "http://"+backend.httpAddr)
		h.Compression = c
		h.Batch = batch
		dests = append(dests, g, h)
	}
	proxy := start(t, "async", dests...)

	for range 2 { // 2 requests of 2 spans: one full batch of 4 for each destination
		if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the backend to get one batch from each destination", func() bool {
		s := backend.p.Stats.Get(model.Traces).Summary()
		return s.Items == 24 && s.Requests == 6
	})

	var page struct {
		Items []struct {
			Request struct {
				ID           uint64 `json:"id"`
				Destinations []struct {
					Destination string `json:"destination"`
					State       string `json:"state"`
					Batch       *struct {
						ID       uint64 `json:"id"`
						Requests int    `json:"requests"`
						Items    int    `json:"items"`
					} `json:"batch"`
				} `json:"destinations"`
			} `json:"request"`
		} `json:"items"`
	}
	eventually(t, "the batch answers on the captured items", func() bool {
		getJSON(t, proxy.api.URL+"/api/v1/captures/tail-traces/items", &page)
		if len(page.Items) != 4 {
			return false
		}
		// The answers come in after the backend got the batches: wait for all.
		for _, it := range page.Items {
			if len(it.Request.Destinations) != 6 {
				return false
			}
			for _, d := range it.Request.Destinations {
				if d.State == "pending" {
					return false
				}
			}
		}
		return true
	})
	for _, it := range page.Items {
		for _, d := range it.Request.Destinations {
			if d.State != "ok" || d.Batch == nil || d.Batch.Requests != 2 || d.Batch.Items != 4 {
				t.Errorf("%s: %+v", d.Destination, d)
			}
		}
	}

	var bp batchesPage
	getJSON(t, proxy.api.URL+"/api/v1/destinations/grpc-zstd/batches", &bp)
	if len(bp.Batches) != 1 || len(bp.Batches[0].RequestIDs) != 2 || bp.Batches[0].Result.State != "ok" {
		t.Errorf("batches %+v", bp)
	}
	if code, _ := sendJSON(t, http.MethodGet, proxy.api.URL+"/api/v1/destinations/nope/batches", nil); code != 404 {
		t.Errorf("unknown destination: %d", code)
	}
}

// A batch that is not full is sent after its timeout.
func TestBatchTimeout(t *testing.T) {
	backend := start(t, "async")
	d := grpcDest("grpc", backend.grpcAddr)
	d.Batch = &config.Batch{Timeout: config.Duration(50 * time.Millisecond)}
	proxy := start(t, "primary", d)
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err) // the primary answers after the batch is sent
	}
	// The pipeline counts a request after the client has its answer.
	eventually(t, "the items on the backend", func() bool {
		return backend.p.Stats.Get(model.Traces).Summary().Items == 2
	})
}

// The HTTP receiver reads zstd and both snappy formats, and refuses
// unknown encodings.
func TestHTTPReceiverEncodings(t *testing.T) {
	proxy := start(t, "async")
	raw, err := proto.Marshal(sampleTraces())
	if err != nil {
		t.Fatal(err)
	}
	for _, enc := range []string{"zstd", "snappy", "x-snappy-framed", "br"} {
		body := framed(t, enc, raw)
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+proxy.httpAddr+"/v1/traces",
			bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/x-protobuf")
		req.Header.Set("Content-Encoding", enc)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		want := http.StatusOK
		if enc == "br" {
			want = http.StatusUnsupportedMediaType
		}
		if res.StatusCode != want {
			t.Errorf("%s: %d", enc, res.StatusCode)
		}
	}
}

func framed(t *testing.T, enc string, raw []byte) []byte {
	t.Helper()
	switch enc {
	case "x-snappy-framed":
		var buf bytes.Buffer
		w := s2.NewWriter(&buf, s2.WriterSnappyCompat())
		_, _ = w.Write(raw)
		_ = w.Close()
		return buf.Bytes()
	case "br":
		return raw
	}
	b, err := compression.Encode(enc, raw)
	if err != nil {
		t.Fatal(fmt.Errorf("%s: %w", enc, err))
	}
	return b
}
