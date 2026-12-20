package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/capture"
)

// feedProxy is a proxy with the given list rate limit and n exported
// span pairs in its traces tail.
func feedProxy(t *testing.T, limit float64, n int) *node {
	t.Helper()
	proxy := startWith(t, "async", func(s *api.Server) { s.Config.UI.ListRateLimit = limit })
	for range n {
		if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "captured", func() bool {
		var p capture.RowPage
		getJSON(t, proxy.api.URL+"/api/v1/captures/tail-traces/rows", &p)
		return p.Total == 2*n
	})
	return proxy
}

// The rows are short items with the feed rate; the full item has the rest.
func TestItemRowsAndFeed(t *testing.T) {
	proxy := feedProxy(t, 50, 3)
	base := proxy.api.URL + "/api/v1/captures/tail-traces"
	var rows capture.RowPage
	getJSON(t, base+"/rows?limit=2&name=get%20/pay", &rows)
	if len(rows.Items) != 2 || rows.NextBefore == 0 || rows.Rate <= 0 || rows.RateLimit != 50 || len(rows.Notes) != 0 {
		t.Fatalf("rows %+v", rows)
	}
	r := rows.Items[0]
	if r.Name != "GET /pay" || r.Service != "checkout" || !r.Error || r.Item["duration_ms"] == nil {
		t.Errorf("row %+v", r)
	}
	// The next page, below the first one and above a given seq.
	var next capture.RowPage
	getJSON(t, base+"/rows?name=GET%20/pay&before="+u(rows.NextBefore), &next)
	if len(next.Items) != 1 || next.Items[0].Seq >= rows.Items[1].Seq {
		t.Errorf("next page %+v", next)
	}
	var page capture.Page
	getJSON(t, base+"/items?after="+u(rows.Items[1].Seq)+"&limit=5000", &page)
	if len(page.Items) != 3 || page.Items[2].Seq <= rows.Items[1].Seq {
		t.Errorf("items after: %d", len(page.Items))
	}
	if len(page.Notes) != 1 || !strings.Contains(page.Notes[0], "at most 1000") {
		t.Errorf("notes %v", page.Notes)
	}
	var g capture.Groups
	getJSON(t, base+"/groups", &g)
	if len(g.Groups) != 2 || g.Groups[0].Count != 3 || g.Groups[0].Errors+g.Groups[1].Errors != 3 || g.Window <= 0 {
		t.Errorf("groups %+v", g)
	}
}

// Above the rate limit the answers say so, and the stream sends no rows.
func TestFastFeed(t *testing.T) {
	proxy := feedProxy(t, 0.1, 2)
	base := proxy.api.URL + "/api/v1/captures/tail-traces"
	var page capture.Page
	getJSON(t, base+"/items", &page)
	if len(page.Items) != 4 || len(page.Notes) == 0 || !strings.Contains(page.Notes[0], "above the list limit") {
		t.Errorf("items %d notes %v", len(page.Items), page.Notes)
	}
	ev := openStream(t, base+"/stream")
	if m := ev(); !m.Fast || len(m.Items) != 0 || m.Rate <= 0 {
		t.Errorf("fast stream message %+v", m)
	}
	// A filter that matches nothing is slow enough: the list comes back.
	ev = openStream(t, base+"/stream?service=other")
	if m := ev(); m.Fast || !m.Reset {
		t.Errorf("filtered stream %+v", m)
	}
}

// The stream sends the newest rows, then only the new rows.
func TestItemStream(t *testing.T) {
	proxy := feedProxy(t, 50, 1)
	ev := openStream(t, proxy.api.URL+"/api/v1/captures/tail-traces/stream?limit=10")
	first := ev()
	if !first.Reset || len(first.Items) != 2 || first.Total != 2 {
		t.Fatalf("first message %+v", first)
	}
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	var m streamMsg
	for m = ev(); len(m.Items) == 0; m = ev() {
	}
	if m.Reset || len(m.Items) != 2 || m.Items[0].Seq <= first.Items[0].Seq || m.Total != 4 {
		t.Errorf("next message %+v", m)
	}
}

type streamMsg struct {
	Reset bool          `json:"reset"`
	Fast  bool          `json:"fast"`
	Items []capture.Row `json:"items"`
	Total int           `json:"total"`
	Rate  float64       `json:"rate"`
}

// openStream opens an item stream and returns a function that reads its
// next message.
func openStream(t *testing.T, url string) func() streamMsg {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		res.Body.Close()
	})
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(nil, 1<<20)
	return func() streamMsg {
		t.Helper()
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var m streamMsg
				if err := json.Unmarshal([]byte(data), &m); err != nil {
					t.Fatal(err)
				}
				return m
			}
		}
		t.Fatalf("stream ended: %v", sc.Err())
		return streamMsg{}
	}
}

func u(n uint64) string { return strconv.FormatUint(n, 10) }
