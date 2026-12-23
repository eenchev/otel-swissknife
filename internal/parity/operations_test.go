package parity

import (
	"encoding/json"
	"net/http"
	"strings"
)

// refusal is the answer to a request that fails: the code and the text,
// without the name of the ingestor that Main adds.
func (d *deployment) refusal(method, path string, body any) m {
	d.t.Helper()
	code, b := d.call(method, path, body)
	return m{"code": code, "error": errorOf(b)}
}

// histogramStory: the destination histograms show while their metric group
// is on.
func histogramStory(d *deployment) any {
	type histogram struct {
		Count  int       `json:"count"`
		Bounds []float64 `json:"bounds"`
	}
	read := func() map[string]histogram {
		var list struct {
			Destinations []struct {
				Histograms map[string]histogram `json:"histograms"`
			} `json:"destinations"`
		}
		d.get("/destinations", &list)
		if len(list.Destinations) == 0 {
			return nil
		}
		return list.Destinations[0].Histograms
	}
	group := func(on bool) int {
		return d.code(http.MethodPut, "/self-metrics", m{"groups": m{"destination_histograms": on}})
	}
	d.send(traces(1, "before"))
	d.captured("before")
	out := m{"at first": len(read()), "turn on": group(true)}
	d.wait("the histograms", func() bool { d.send(traces(2, "after")); return read()["batch_items"].Count > 0 })
	h := read()
	out["bounds"] = m{"latency": h["latency_seconds"].Bounds, "payload": h["payload_bytes"].Bounds, "items": h["batch_items"].Bounds}
	out["turn off"] = group(false)
	out["at the end"] = len(read())
	return out
}

// historyStory: the removal of the stats history empties the long ranges,
// and new traffic shows again.
func historyStory(d *deployment) any {
	items := func() int {
		var h struct {
			Totals struct {
				Items int `json:"items"`
			} `json:"totals"`
		}
		d.get("/stats/traces/history?range=1h", &h)
		return h.Totals.Items
	}
	d.send(traces(1, "one"))
	d.send(traces(2, "two"))
	d.wait("the traffic in the history", func() bool { return items() == 2 })
	out := m{"remove": d.code(http.MethodDelete, "/stats/history", nil), "after": items()}
	// A removal takes the full second in which it runs: send until it shows.
	out["new traffic"] = poll(absent, func() bool { d.send(traces(3, "three")); return items() > 0 })
	return out
}

// runStory: a load shows in the list as soon as its start and its stop
// answer.
func runStory(d *deployment) any {
	type run struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	state := func(id string) string {
		var l struct {
			Loads []run `json:"loads"`
		}
		d.get("/loads", &l)
		for _, r := range l.Loads {
			if r.ID == id {
				return r.State
			}
		}
		return "not in the list"
	}
	otlp := `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"0102030405060708","name":"load"}]}]}]}`
	var r run
	code, b := d.call(http.MethodPost, "/loads", m{"signal": "traces", "otlp": otlp, "target": m{"destination": "backend"}, "rate": 5, "duration_s": 60})
	_ = json.Unmarshal(b, &r)
	out := m{"start": code, "answer": r.State, "error": errorOf(b), "after the start": state(r.ID)}
	out["stop"] = d.code(http.MethodPost, "/loads/"+r.ID+"/stop", nil)
	out["after the stop"] = state(r.ID)
	d.wait("the end", func() bool { return strings.HasPrefix(state(r.ID), "stop") })
	return out
}

func errorOf(b []byte) string {
	var ans struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(b, &ans)
	return ans.Error
}
