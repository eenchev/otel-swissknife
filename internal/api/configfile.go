package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/selftel"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

func (s *Server) configFileRoutes(h route) {
	h("GET /api/v1/config/file", do("Get the config file status and the diff against the live config", s.configFile))
	h("POST /api/v1/config/save", withBody[saveBody](do("Save the live config to the file", s.saveConfig)))
	h("POST /api/v1/config/reload", do("Read the config file again", s.reloadConfig))
	h("PUT /api/v1/config/autosave", withBody[autosaveBody](do("Turn autosave on or off", s.setAutosave)))
}

// autosaved wraps a handler that changes the live config: after it
// succeeds, the change is saved when autosave is on. The changes run one
// at a time, each with its save: an older config never overwrites a newer
// one in the file. An autosave failure does not fail the change; the UI
// shows it.
func autosaved[A any](s *Server, fn func(*http.Request) (A, error)) func(*http.Request) (A, error) {
	return func(r *http.Request) (A, error) {
		s.changing.Lock()
		defer s.changing.Unlock()
		v, err := fn(r)
		if err == nil && s.File != nil {
			if aerr := s.File.AutoSave(s.liveConfig()); aerr != nil {
				slog.WarnContext(r.Context(), "autosave failed", "error", aerr)
			}
		}
		return v, err
	}
}

type autosaveBody struct {
	Enabled bool `json:"enabled"`
}

// setAutosave turns autosave on or off. Turning it on saves right away, so
// the file also remembers the setting; turning it off saves that too.
func (s *Server) setAutosave(r *http.Request) (configFileBody, error) {
	f, err := s.file()
	if err != nil {
		return configFileBody{}, err
	}
	var b autosaveBody
	if err := decode(r, &b); err != nil {
		return configFileBody{}, err
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	f.SetAutosave(b.Enabled)
	if err := f.Save(s.liveConfig(), "", false); err != nil {
		f.SetAutosave(!b.Enabled)
		if errors.Is(err, config.ErrConflict) {
			return configFileBody{}, httpError{http.StatusConflict, err.Error()}
		}
		return configFileBody{}, badRequest(err)
	}
	return s.configFile(r)
}

// liveConfig is the initial config with the receivers, response mode,
// destinations and (non-tail) captures as they are now.
func (s *Server) liveConfig() *config.Config {
	cfg := *s.Config
	for kind, l := range cfg.Receivers.Listeners() {
		*l = s.Receivers.Config(kind)
	}
	cfg.Receivers.Kafka = s.Receivers.KafkaConfig()
	cfg.ResponseMode = s.P.Forward.Mode()
	cfg.ServiceAttributes = serviceAttrs()
	if s.File != nil {
		cfg.File.Autosave = s.File.Autosave()
	}
	cfg.Destinations = s.P.Forward.Configs()
	cfg.Processors = s.P.Processors().Config()
	cfg.Limits = s.P.Limits()
	cfg.ClockSkew = s.P.Clock.Settings()
	cfg.Duplicates = s.P.Dups.Settings()
	if s.Registry != nil {
		cfg.Contracts.Registry = s.Registry.Paths()
	}
	cfg.SelfMetrics = s.SelfMetrics.Get()
	s.Telemetry.Get().Apply(&cfg.Telemetry)
	if smp := s.P.Sampler(); smp != nil {
		cfg.Sampling = smp.Config()
	}
	cfg.Captures = nil
	for _, c := range s.P.Captures.List("") {
		if !c.Tail {
			cfg.Captures = append(cfg.Captures, c.Definition)
		}
	}
	return &cfg
}

type configFileBody struct {
	config.FileStatus
	// Modified is true when the live receivers or destinations differ
	// from the file.
	Modified bool       `json:"modified"`
	Diff     []diffLine `json:"diff"`
}

func (s *Server) file() (*config.File, error) {
	if s.File == nil {
		return nil, httpError{http.StatusNotFound, "config file support is not enabled"}
	}
	return s.File, nil
}

func (s *Server) configFile(*http.Request) (configFileBody, error) {
	f, err := s.file()
	if err != nil {
		return configFileBody{}, err
	}
	current, proposed, err := f.Render(s.liveConfig())
	if err != nil {
		return configFileBody{}, err
	}
	// The diff shows no secrets: both sides are redacted.
	if c, rerr := config.RedactYAML(current); rerr == nil && len(current) > 0 {
		current = c
	}
	if p, rerr := config.RedactYAML(proposed); rerr == nil {
		proposed = p
	}
	d := lineDiff(string(current), string(proposed))
	b := configFileBody{FileStatus: f.Status(), Diff: d}
	for _, l := range d {
		if l.Op != " " {
			b.Modified = true
			break
		}
	}
	return b, nil
}

type saveBody struct {
	Path  string `json:"path"`  // only when started without --config
	Force bool   `json:"force"` // overwrite a file changed on disk
}

func (s *Server) saveConfig(r *http.Request) (configFileBody, error) {
	f, err := s.file()
	if err != nil {
		return configFileBody{}, err
	}
	var b saveBody
	if err := decode(r, &b); err != nil {
		return configFileBody{}, err
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	if err := f.Save(s.liveConfig(), b.Path, b.Force); err != nil {
		if errors.Is(err, config.ErrConflict) {
			return configFileBody{}, httpError{http.StatusConflict, err.Error()}
		}
		return configFileBody{}, badRequest(err)
	}
	return s.configFile(r)
}

func (s *Server) configFileRaw(raw func(rawRoute, http.HandlerFunc)) {
	raw(rawRoute{
		"GET /api/v1/config/file/download",
		"Download the config file with the UI changes, as Save would write it, with secrets redacted",
		"application/yaml", nil,
	}, s.downloadConfig)
}

// downloadConfig sends the config file as Save would write it, with the
// UI changes and with the secrets redacted.
func (s *Server) downloadConfig(w http.ResponseWriter, _ *http.Request) {
	f, err := s.file()
	if err != nil {
		writeErr(w, err)
		return
	}
	name, data, err := f.Download(s.liveConfig())
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	_, _ = w.Write(data)
}

// reloadConfig discards the UI changes: receivers, response mode and
// destinations go back to what the file says.
func (s *Server) reloadConfig(r *http.Request) (configFileBody, error) {
	if err := s.Reload(); err != nil {
		return configFileBody{}, err
	}
	return s.configFile(r)
}

// Reload reads the config file again and applies its receivers, response
// mode, destinations, processors, limits, sampling, clock-skew and duplicate
// settings and the self-metric groups. SIGHUP and the reload endpoint call
// it. The chart of every signal marks the reload.
func (s *Server) Reload() error {
	err := s.reload()
	text := "config reloaded"
	if err != nil {
		text = "config reload failed: " + err.Error()
	}
	s.P.Stats.Event(stats.EventReload, text)
	return err
}

// checkRole refuses a reloaded config with another role.
func (s *Server) checkRole(cfg *config.Config) error {
	if s.Config != nil && cfg.Runtime.Role != s.Config.Runtime.Role {
		return fmt.Errorf("runtime.role changed from %s to %s: a role change needs a restart",
			s.Config.Runtime.Role, cfg.Runtime.Role)
	}
	return nil
}

func (s *Server) reload() error {
	f, err := s.file()
	if err != nil {
		return err
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	err = f.Reload(func(cfg *config.Config) error {
		if err := s.checkRole(cfg); err != nil {
			return err
		}
		full, fits := s.withDesired(cfg)
		if err := s.applyOrRestore(full); err != nil {
			return err
		}
		s.desired.base.Store(cfg)
		if !fits {
			s.desired.cluster, s.desired.own = config.DesiredSettings{}, config.DesiredSettings{}
		}
		return nil
	})
	if err != nil {
		return badRequest(err)
	}
	return nil
}

// applyOrRestore applies the runtime settings of cfg, all or nothing: on
// an error it puts the previous settings back. The caller holds
// s.changing.
func (s *Server) applyOrRestore(cfg *config.Config) error {
	// The processors compile before anything changes: config.Validate does
	// not compile them.
	if _, err := transform.Compile(cfg.Processors); err != nil {
		return err
	}
	prev := s.liveConfig()
	err := s.applyRuntime(cfg)
	if err == nil {
		return nil
	}
	if rerr := s.applyRuntime(prev); rerr != nil {
		slog.Error("config: restoring the previous settings", "err", rerr)
	}
	return err
}

// applyRuntime applies the runtime settings of cfg: receivers, response
// mode, destinations, processors, limits, sampling, detectors and the
// self-metrics.
func (s *Server) applyRuntime(cfg *config.Config) error {
	for kind, l := range cfg.Receivers.Listeners() {
		if !reflect.DeepEqual(s.Receivers.Config(kind), *l) {
			if err := s.Receivers.Apply(kind, *l); err != nil {
				return badRequest(err)
			}
		}
	}
	if !reflect.DeepEqual(s.Receivers.KafkaConfig(), cfg.Receivers.Kafka) {
		if err := s.Receivers.ApplyKafka(cfg.Receivers.Kafka); err != nil {
			return badRequest(err)
		}
	}
	if err := s.P.Forward.SetMode(cfg.ResponseMode); err != nil {
		return badRequest(err)
	}
	model.SetServiceAttributes(cfg.ServiceAttributes)
	if err := s.syncDestinations(cfg.Destinations); err != nil {
		return badRequest(err)
	}
	if err := s.P.SetProcessors(cfg.Processors); err != nil {
		return badRequest(err)
	}
	if err := s.P.SetLimits(cfg.Limits); err != nil {
		return badRequest(err)
	}
	if err := s.P.SetSampling(cfg.Sampling); err != nil {
		return badRequest(err)
	}
	if err := errors.Join(s.Registry.Set(cfg.Contracts.Registry),
		s.P.SetClockSkew(cfg.ClockSkew), s.P.SetDuplicates(cfg.Duplicates)); err != nil {
		return badRequest(err)
	}
	return s.applyStats(cfg)
}

// applyStats applies the self-metrics groups and the telemetry of a
// reloaded config.
func (s *Server) applyStats(cfg *config.Config) error {
	if s.SelfMetrics != nil {
		if err := s.SelfMetrics.Set(cfg.SelfMetrics); err != nil {
			return err
		}
	}
	s.syncHistograms()
	if err := s.Telemetry.Set(selftel.SettingsOf(cfg.Telemetry)); err != nil {
		return badRequest(err)
	}
	return nil
}

// reloadEndpoint serves the configured HTTP reload endpoint.
func (s *Server) reloadEndpoint(w http.ResponseWriter, r *http.Request) {
	if err := s.Reload(); err != nil { //nolint:contextcheck // receivers use their own shutdown timeout
		slog.WarnContext(r.Context(), "config reload failed", "err", err)
		writeErr(w, err)
		return
	}
	slog.InfoContext(r.Context(), "config reloaded", "by", "http")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// syncDestinations makes the live destinations equal to want, leaving
// unchanged ones running.
func (s *Server) syncDestinations(want []config.Destination) error {
	keep := map[string]config.Destination{}
	for _, d := range want {
		keep[d.Name] = d
	}
	for _, d := range s.P.Forward.Configs() {
		if _, ok := keep[d.Name]; !ok {
			if err := s.P.Forward.Remove(d.Name); err != nil {
				return err
			}
		}
	}
	for _, d := range want {
		cur, ok := s.P.Forward.Config(d.Name)
		var err error
		switch {
		case !ok:
			_, err = s.P.Forward.Add(d)
		case !reflect.DeepEqual(cur, d):
			_, err = s.P.Forward.Update(d.Name, d)
		}
		if err != nil {
			return err
		}
	}
	names := make([]string, len(want))
	for i, d := range want {
		names[i] = d.Name
	}
	s.P.Forward.Reorder(names)
	return nil
}

// diffLine is one line of a line diff: Op is " ", "-" or "+".
type diffLine struct {
	Op   string `json:"op"`
	Text string `json:"text"`
}

// lineDiff is a longest-common-subsequence diff of two small texts.
func lineDiff(a, b string) []diffLine {
	x, y := splitLines(a), splitLines(b)
	// lcs[i][j] is the LCS length of x[i:] and y[j:].
	lcs := make([][]int, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	out := make([]diffLine, 0, len(x)+len(y))
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			out = append(out, diffLine{" ", x[i]})
			i++
			j++
		case j < len(y) && (i == len(x) || lcs[i][j+1] >= lcs[i+1][j]):
			out = append(out, diffLine{"+", y[j]})
			j++
		default:
			out = append(out, diffLine{"-", x[i]})
			i++
		}
	}
	return out
}

func splitLines(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
