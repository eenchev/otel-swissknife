package api

import (
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/cluster"
)

// runMemory keeps the answers to the last starts and stops of runs on the
// ingestors. The live record of an ingestor shows a change of a run up to
// one status interval later: until then, Main shows the answer, so that a
// new run is in the list at once, as in the standalone role.
type runMemory struct {
	mu   sync.Mutex
	runs map[runKey]rememberedRun
}

type runKey struct{ kind, ingestor, id string }

type rememberedRun struct {
	liveRun
	// done is the time of the answer by the clock of the ingestor, at by the
	// clock of Main.
	done, at time.Time
}

// runMemoryKeep is how long Main shows a run of an ingestor that has no
// live record.
const runMemoryKeep = time.Minute

func (m *runMemory) add(kind string, r liveRun, done time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runs == nil {
		m.runs = map[runKey]rememberedRun{}
	}
	m.runs[runKey{kind, r.ingestor, r.fields().ID}] = rememberedRun{r, done, time.Now()}
}

// merge puts the answers that are newer than the live records into runs,
// and forgets the other ones.
func (m *runMemory) merge(kind string, runs []liveRun, lives []cluster.Live) []liveRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, r := range m.runs {
		if k.kind != kind {
			continue
		}
		i := slices.IndexFunc(lives, func(l cluster.Live) bool { return l.Instance == k.ingestor })
		if (i >= 0 && lives[i].Updated.After(r.done)) || time.Since(r.at) > runMemoryKeep {
			delete(m.runs, k)
			continue
		}
		j := slices.IndexFunc(runs, func(x liveRun) bool { return x.ingestor == k.ingestor && x.fields().ID == k.id })
		if j >= 0 {
			runs[j] = r.liveRun
		} else {
			runs = append(runs, r.liveRun)
		}
	}
	slices.SortStableFunc(runs, func(a, b liveRun) int { return b.fields().Started.Compare(a.fields().Started) })
	return runs
}

// runFields are the fields of a run that Main reads.
type runFields struct {
	ID      string    `json:"id"`
	Started time.Time `json:"started"`
}

func (r liveRun) fields() runFields {
	var f runFields
	_ = json.Unmarshal(r.raw, &f)
	return f
}
