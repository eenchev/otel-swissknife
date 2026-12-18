package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/mcpserver"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func sampleProfiles(service string, id byte) *colprofilespb.ExportProfilesServiceRequest {
	return testutil.Profiles(service, "cpu/nanoseconds", id,
		testutil.Stack{Frames: []string{"parseJSON", "handle", "main"}, Value: 30},
		testutil.Stack{Frames: []string{"handle", "main"}, Value: 10})
}

func exportProfiles(t *testing.T, addr string, req *colprofilespb.ExportProfilesServiceRequest) error {
	t.Helper()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return conn.Invoke(ctx, colprofilespb.ProfilesService_Export_FullMethodName, req,
		&colprofilespb.ExportProfilesServiceResponse{})
}

type functionsPage struct {
	SampleType  string                 `json:"sample_type"`
	SampleTypes []string               `json:"sample_types"`
	Profiles    int                    `json:"profiles"`
	Functions   []capture.FunctionStat `json:"functions"`
}

// Profiles come in over gRPC, OTLP/HTTP protobuf and OTLP/HTTP JSON, go to
// a gRPC and a batching HTTP destination, and are captured with their
// function table.
func TestProfiles(t *testing.T) {
	backend := start(t, "async")
	h := withProfiles(httpDest("http-backend", "http://"+backend.httpAddr))
	h.Batch = &config.Batch{Enabled: true, MaxItems: 2, Timeout: config.Duration(time.Minute)}
	proxy := start(t, "primary", withProfiles(grpcDest("grpc-backend", backend.grpcAddr)), h)

	if err := exportProfiles(t, proxy.grpcAddr, sampleProfiles("api", 1)); err != nil {
		t.Fatal(err)
	}
	raw, _ := proto.Marshal(sampleProfiles("worker", 2))
	if code := post(t, "http://"+proxy.httpAddr+"/v1development/profiles", "application/x-protobuf", raw); code != 200 {
		t.Fatalf("http/protobuf: %d", code)
	}
	tmpl, err := compose.Template(model.Profiles, "cpu")
	if err != nil {
		t.Fatal(err)
	}
	body, err := compose.Resolve(tmpl, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if code := post(t, "http://"+proxy.httpAddr+"/v1development/profiles", "application/json", []byte(body)); code != 200 {
		t.Fatalf("http/json: %d", code)
	}
	// gRPC: 3 profiles. HTTP: one batch of the first two (two
	// dictionaries in one request); the third waits for the long timeout.
	eventually(t, "the profiles at the backend", func() bool {
		s := backend.p.Stats.Get(model.Profiles).Summary()
		return s.Items == 5 && s.ByTransport["grpc"] == 3 && s.ByTransport["http/protobuf"] == 1
	})
	var fp functionsPage
	eventually(t, "the batch to keep the frames of each profile", func() bool {
		getJSON(t, backend.api.URL+"/api/v1/profiles/functions?sample_type=cpu/nanoseconds", &fp)
		return fp.Profiles == 5
	})
	self := map[string]int64{}
	for _, f := range fp.Functions {
		self[f.Function] = f.Self
	}
	// handle is in the test profiles (4 at the backend), handleRequest in
	// the composer's profile (1).
	if fp.Functions[0].Function != "parseJSON" || self["handle"] != 4*10 || self["handleRequest"] != 10_000_000 {
		t.Errorf("backend functions %+v", fp)
	}

	eventually(t, "the proxy tail", func() bool {
		getJSON(t, proxy.api.URL+"/api/v1/profiles/functions", &fp)
		return fp.Profiles == 3
	})
	if fp.SampleType != "cpu/nanoseconds" || len(fp.SampleTypes) != 1 {
		t.Errorf("sample types %+v", fp)
	}
	byName := map[string]capture.FunctionStat{}
	for _, f := range fp.Functions {
		byName[f.Function] = f
	}
	if byName["main"].Total != 2*40+40_000_000 || byName["handle"].Self != 2*10 {
		t.Errorf("functions %+v", fp.Functions)
	}

	var flame capture.ProfileFlame
	getJSON(t, proxy.api.URL+"/api/v1/profiles/flame", &flame)
	if flame.Profiles != 3 || flame.Frames[0].Total != 2*40+40_000_000 || flame.Frames[1].Name != "main" {
		t.Errorf("flame %+v", flame)
	}
	if code, body := sendJSON(t, http.MethodGet, proxy.api.URL+"/api/v1/profiles/flame?seq=999999", nil); code != 404 || !strings.Contains(string(body), "item not in buffer") {
		t.Errorf("flame of a missing item: %d %s", code, body)
	}
	testProfileCapture(t, proxy)
	testProfilesMCP(t, proxy)
}

// A capture keeps only the profiles with a frame of one function.
func testProfileCapture(t *testing.T, proxy *node) {
	t.Helper()
	code, b := postJSON(t, proxy.api.URL+"/api/v1/captures", map[string]any{
		"id": "hot", "signal": "profiles",
		"match": []map[string]any{{"field": "function", "op": "eq", "value": "parseJSON"}},
	})
	if code != 200 {
		t.Fatalf("create capture: %d %s", code, b)
	}
	if err := exportProfiles(t, proxy.grpcAddr, testutil.Profiles("db", "alloc_space/bytes", 3,
		testutil.Stack{Frames: []string{"malloc"}, Value: 1})); err != nil {
		t.Fatal(err)
	}
	if err := exportProfiles(t, proxy.grpcAddr, sampleProfiles("api", 4)); err != nil {
		t.Fatal(err)
	}
	var page struct {
		Items []struct {
			Service string         `json:"service"`
			Item    map[string]any `json:"item"`
		} `json:"items"`
	}
	eventually(t, "the matching profile", func() bool {
		getJSON(t, proxy.api.URL+"/api/v1/captures/hot/items", &page)
		return len(page.Items) == 1
	})
	if page.Items[0].Service != "api" || page.Items[0].Item["profile_id"] != strings.Repeat("04", 16) {
		t.Errorf("captured %+v", page.Items[0])
	}
	if code, _ := sendJSON(t, http.MethodGet, proxy.api.URL+"/api/v1/profiles/functions?capture=tail-traces", nil); code != 400 {
		t.Errorf("a traces capture: %d", code)
	}
	if code, _ := sendJSON(t, http.MethodGet, proxy.api.URL+"/api/v1/profiles/functions?capture=nope", nil); code != 404 {
		t.Errorf("no capture: %d", code)
	}
	if code, _ := postJSON(t, proxy.api.URL+"/api/v1/captures", map[string]any{
		"id": "bad", "signal": "profiles", "sampling": map[string]any{"mode": "trace", "percent": 10},
	}); code != 400 {
		t.Errorf("trace sampling of profiles: %d", code)
	}
	if code, _ := putJSON(t, proxy.api.URL+"/api/v1/processors", map[string]any{"processors": []map[string]any{{
		"name": "p", "type": "transform", "signal": "profiles", "statements": []string{"set(x, 1)"},
	}}}); code != 400 {
		t.Errorf("a profiles processor: %d", code)
	}
}

func testProfilesMCP(t *testing.T, proxy *node) {
	t.Helper()
	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL })
	cs := mcpSession(t, hs.URL)
	out, isErr := callText(t, cs, "get_profile_functions", map[string]any{"limit": 2})
	if isErr || !strings.Contains(out, "parseJSON") {
		t.Errorf("get_profile_functions: %v %s", isErr, out)
	}
	out, isErr = callText(t, cs, "get_profile_flame", map[string]any{})
	if isErr || !strings.Contains(out, `"name":"parseJSON"`) {
		t.Errorf("get_profile_flame: %v %s", isErr, out)
	}
	out, isErr = callText(t, cs, "get_signal_stats", map[string]any{"signal": "profiles"})
	if isErr || !strings.Contains(out, `"item_noun":"profiles"`) {
		t.Errorf("get_signal_stats: %v %s", isErr, out)
	}
}

// A captured profile is edited and sent again, and the composer's
// template goes through the proxy.
func TestComposeProfiles(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", withProfiles(httpDest("http-backend", "http://"+backend.httpAddr)))
	base := proxy.api.URL + "/api/v1"
	if err := exportProfiles(t, proxy.grpcAddr, sampleProfiles("api", 1)); err != nil {
		t.Fatal(err)
	}
	var page capture.Page
	eventually(t, "the captured profile", func() bool {
		getJSON(t, base+"/captures/tail-profiles/items", &page)
		return len(page.Items) == 1
	})
	code, out := postJSON(t, base+"/compose/from-capture",
		map[string]any{"capture": "tail-profiles", "seqs": []uint64{page.Items[0].Seq}})
	var built struct {
		OTLP  string `json:"otlp"`
		Items int    `json:"items"`
	}
	_ = json.Unmarshal(out, &built)
	if code != 200 || built.Items != 1 || !strings.Contains(built.OTLP, "parseJSON") {
		t.Fatalf("from-capture: %d %s", code, out)
	}
	code, out = postJSON(t, base+"/compose/send", compose.SendRequest{
		Signal: model.Profiles, OTLP: built.OTLP, Route: "direct", Target: compose.Target{Destination: "http-backend"},
		Edits: compose.Edits{ShiftToNow: true, SetResource: map[string]string{"service.name": "again"}},
	})
	var res compose.Result
	_ = json.Unmarshal(out, &res)
	if code != 200 || len(res.Attempts) != 1 || res.Attempts[0].State != "ok" {
		t.Fatalf("send: %d %s", code, out)
	}
	eventually(t, "the forwarded and the sent profile", func() bool {
		return backend.p.Stats.Get(model.Profiles).Summary().Items == 2
	})

	var tpl struct {
		OTLP string `json:"otlp"`
	}
	getJSON(t, base+"/compose/template?signal=profiles", &tpl)
	code, out = postJSON(t, base+"/compose/send", compose.SendRequest{Signal: model.Profiles, OTLP: tpl.OTLP, Route: "proxy"})
	if code != 200 {
		t.Fatalf("send via proxy: %d %s", code, out)
	}
	eventually(t, "the template at the backend", func() bool {
		return backend.p.Stats.Get(model.Profiles).Summary().Items == 3
	})
}

// withProfiles makes a destination send all signals: by default, a
// destination does not send profiles.
func withProfiles(d config.Destination) config.Destination {
	d.Signals = model.AllSignals
	return d
}
