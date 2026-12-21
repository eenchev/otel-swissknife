package e2e

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// publishLive writes a live record of an ingestor with n trace requests.
func publishLive(t *testing.T, ls *cluster.LiveStore, instance string, n int) {
	t.Helper()
	now := time.Now().UTC()
	reqs := make([]flow.RequestView, n)
	for i := range reqs {
		reqs[i] = flow.RequestView{ID: uint64(i + 1), Signal: model.Traces, Received: now, Status: "ok", Items: 2}
	}
	l := &cluster.Live{Instance: instance, Boot: "b1", Updated: now, Signals: map[model.Signal]cluster.LiveSignal{
		model.Traces: {
			Detail: stats.Detail{
				Summary: stats.Summary{Signal: model.Traces, ItemNoun: "spans", Requests: uint64(n), Items: uint64(2 * n)},
				History: []stats.Point{{Time: now.Unix(), Requests: uint64(n)}},
			},
			Attributes: stats.Attributes{Resource: []stats.AttrKey{{Key: "service.name", Count: uint64(n)}}},
			Requests:   reqs,
		},
	}}
	if err := ls.Publish(t.Context(), l); err != nil {
		t.Fatal(err)
	}
}

func TestMainShowsTrafficOfIngestors(t *testing.T) {
	sh := newShared(t)
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	publishLive(t, ls, "ing-1", 2)
	publishLive(t, ls, "ing-2", 3)
	ts := mainAPI(t, sh, func(s *api.Server) {
		s.Live = cluster.NewLiveView(ls, time.Millisecond, time.Minute)
		s.Receivers = receiver.New(s.P)
	})

	var d stats.Detail
	if code := getStatus(t, ts.URL+"/api/v1/stats/traces", &d); code != 200 || d.Requests != 5 || d.Items != 10 {
		t.Fatalf("stats: %d %+v", code, d.Summary)
	}
	var a stats.Attributes
	getStatus(t, ts.URL+"/api/v1/stats/traces/attributes", &a)
	if len(a.Resource) != 1 || a.Resource[0].Count != 5 {
		t.Fatalf("attributes: %+v", a)
	}
	var reqs struct {
		Requests []flow.RequestView `json:"requests"`
	}
	getStatus(t, ts.URL+"/api/v1/requests/traces?limit=4", &reqs)
	if len(reqs.Requests) != 4 {
		t.Fatalf("requests: %+v", reqs)
	}
	ids := map[uint64]bool{}
	getStatus(t, ts.URL+"/api/v1/requests/traces", &reqs)
	for _, r := range reqs.Requests {
		if r.Source == nil || r.Source.Ingestor == "" {
			t.Fatalf("a request must name its ingestor: %+v", r)
		}
		ids[r.ID] = true
	}
	if len(ids) != 5 {
		t.Fatalf("the ids must be unique: %v", ids)
	}
	var ov struct {
		Signals []stats.Detail `json:"signals"`
	}
	getStatus(t, ts.URL+"/api/v1/stats/overview", &ov)
	if len(ov.Signals) == 0 || ov.Signals[0].Requests != 5 {
		t.Fatalf("overview: %+v", ov.Signals)
	}
	for _, u := range []string{"/api/v1/requests/traces", "/api/v1/stats/traces/reset"} {
		method := http.MethodDelete
		if u != "/api/v1/requests/traces" {
			method = http.MethodPost
		}
		req, _ := http.NewRequestWithContext(context.Background(), method, ts.URL+u, http.NoBody)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s %s on Main: %d", method, u, resp.StatusCode)
		}
	}
}
