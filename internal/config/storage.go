package config

import (
	"time"

	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// StorageSettings is where the proxy keeps the raw items of the captures
// with persist: true and the stats history, and for how long
// (docs/storage.md, docs/retention.md).
type StorageSettings struct {
	// Config selects the store type: file, sqlite or s3.
	storage.Config `yaml:",inline"`
	// DataDir is the folder of the file store (and the default folder of
	// the SQLite file). Without it, the file store keeps nothing on disk.
	DataDir      string   `yaml:"data_dir,omitempty" json:"data_dir"`
	SaveInterval Duration `yaml:"save_interval,omitempty" json:"save_interval"`
	// Raw caps the raw items, in memory and in the store.
	Raw Retention `yaml:"raw,omitempty" json:"raw"`
	// Stats is the stats history: the statistics after the raw items
	// expire.
	Stats StatsHistory `yaml:"stats,omitempty" json:"stats"`
}

// Retention caps the raw items. The oldest items go first.
type Retention struct {
	MaxAge  Duration `yaml:"max_age,omitempty" json:"max_age"`
	MaxSize ByteSize `yaml:"max_size,omitempty" json:"max_size"`
}

// StatsHistory sets the steps of the stats history and how long each one
// stays.
type StatsHistory struct {
	// Enabled is true by default.
	Enabled     *bool        `yaml:"enabled,omitempty" json:"enabled"`
	Resolutions []Resolution `yaml:"resolutions,omitempty" json:"resolutions"`
	// TopKeys is the length of each top list of one hour.
	TopKeys int `yaml:"top_keys,omitempty" json:"top_keys"`
}

// Resolution is one step of the stats history.
type Resolution struct {
	Step Duration `yaml:"step" json:"step"`
	Keep Duration `yaml:"keep" json:"keep"`
}

// On reports whether the stats history is on.
func (s StatsHistory) On() bool { return s.Enabled == nil || *s.Enabled }

// Levels returns the resolutions as history levels.
func (s StatsHistory) Levels() []history.Level {
	out := make([]history.Level, 0, len(s.Resolutions))
	for _, r := range s.Resolutions {
		out = append(out, history.Level{Step: r.Step.D(), Keep: r.Keep.D()})
	}
	return out
}

const day = 24 * time.Hour

func (s *StorageSettings) validate() error {
	orDefault(&s.SaveInterval, Duration(30*time.Second))
	orDefault(&s.Raw.MaxAge, Duration(day))
	orDefault(&s.Raw.MaxSize, ByteSize(1<<30))
	if len(s.Stats.Resolutions) == 0 {
		s.Stats.Resolutions = []Resolution{
			{Step: Duration(time.Minute), Keep: Duration(7 * day)},
			{Step: Duration(time.Hour), Keep: Duration(90 * day)},
		}
	}
	orDefault(&s.Stats.TopKeys, 100)
	if err := history.Validate(s.Stats.Levels()); err != nil {
		return err
	}
	return s.Config.Validate(s.DataDir)
}
