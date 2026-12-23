package parity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// bundleTimes are the fields of a bundle that change from run to run. The
// items of a bundle are in "imported items".
var bundleTimes = []string{"exported_at", "from", "created", "items", "first", "last", "bundled", "newest"}

// bundleStory: download a capture as JSON lines and as a bundle, import the
// bundle, and follow the capture live. The bundle has no sensitive value.
func bundleStory(d *deployment) any {
	d.send(shop())
	d.holds("all", shopSpans)
	code, lines := d.call(http.MethodGet, "/captures/all/export", nil)
	exported := []any{}
	for l := range bytes.Lines(lines) {
		exported = append(exported, d.clean(l))
	}
	out := m{"export": inOrder(m{"code": code, "answer": m{"items": exported}})}

	code, b := d.call(http.MethodGet, "/captures/all/bundle?keys=http.route", nil)
	out["bundle"] = m{
		"code": code, "email": strings.Contains(string(b), "jane@example.com"), "route": strings.Contains(string(b), "/orders"),
		"content": d.clean(b, bundleTimes...),
	}
	var bundle map[string]any
	if err := json.Unmarshal(b, &bundle); err != nil {
		d.t.Fatal(err)
	}
	var in struct {
		Capture struct {
			ID string `json:"id"`
		} `json:"capture"`
	}
	code, b = d.call(http.MethodPost, "/captures/import", bundle)
	if err := json.Unmarshal(b, &in); err != nil || code != http.StatusOK {
		d.t.Fatalf("import: %d %s", code, b)
	}
	out["import"] = d.clean(b, bundleTimes...)
	d.holds(in.Capture.ID, shopSpans)
	out["imported items"] = inOrder(d.value(http.MethodGet, "/captures/"+in.Capture.ID+"/items", nil))
	bundle["version"] = 99
	out["bad version"] = d.value(http.MethodPost, "/captures/import", bundle)
	out["no bundle"] = d.value(http.MethodPost, "/captures/import", m{})
	out["bundle of an unknown capture"] = d.value(http.MethodGet, "/captures/none/bundle", nil)
	out["bad limit"] = d.value(http.MethodGet, "/captures/all/bundle?limit=-1", nil)
	out["stream"] = d.follow("all", func() { d.send(traces(7, "GET /live", testutil.Str("http.route", "/live"))) }, "GET /live")
	return out
}

// follow reads the live stream of a capture: the first message, then send,
// and then the row with the name. It returns the two.
func (d *deployment) follow(id string, send func(), name string) any {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(d.t.Context(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.api+"/api/v1/captures/"+id+"/stream", http.NoBody)
	if err != nil {
		d.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := m{"code": resp.StatusCode, "type": resp.Header.Get("Content-Type")}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(nil, 1<<20)
	first := true
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		var msg struct {
			Reset bool             `json:"reset"`
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal([]byte(data), &msg); err != nil {
			d.t.Fatal(err)
		}
		if first {
			first = false
			out["reset"], out["rows"] = msg.Reset, len(msg.Items)
			send()
		}
		if i := slices.IndexFunc(msg.Items, func(it map[string]any) bool { return it["name"] == name }); i >= 0 {
			// The backend can answer before or after the row is in a message.
			out["row"] = without(msg.Items[i], append([]string{"status"}, volatile...))
			return out
		}
	}
	d.t.Fatalf("the stream ended without %s: %v", name, sc.Err())
	return nil
}

// toolStory: the pages that check or make a text, and the attributes and
// fields that the filters offer.
func toolStory(d *deployment) any {
	d.send(shop())
	d.holds("all", shopSpans)
	d.wait("the attributes", func() bool {
		_, b := d.call(http.MethodGet, "/stats/traces/attributes", nil)
		return strings.Contains(string(b), "db.system.name") && strings.Contains(string(b), "/health")
	})
	config := collectorConfig("debug") + "bogus: {}\n"
	return m{
		"attributes":      d.value(http.MethodGet, "/stats/traces/attributes", nil),
		"fields":          d.value(http.MethodGet, "/meta/traces", nil),
		"templates":       d.value(http.MethodGet, "/compose/templates", nil),
		"targets":         d.value(http.MethodGet, "/lint/collector/targets", nil),
		"collector":       d.value(http.MethodPost, "/lint/collector", m{"config": config}),
		"old collector":   d.value(http.MethodPost, "/lint/collector", m{"config": config, "target": m{"version": "0.1.0"}}),
		"validate is off": d.value(http.MethodPost, "/lint/collector", m{"config": config, "validate": true}),
		"ottl": d.value(http.MethodPost, "/lint/ottl", m{
			"signal": "traces", "statements": []string{`set(attributes["a"], 1)`, `drop everything`},
		}),
		"schema": d.code(http.MethodGet, "/openapi.json", nil),
	}
}
