package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/config"
)

func (s *Server) configFileRoutes(h route) {
	h("GET /api/v1/config/file", do("Get the config file status and the diff against the live config", s.configFile))
	h("POST /api/v1/config/save", withBody[saveBody](do("Save the live config to the file", s.saveConfig)))
	h("POST /api/v1/config/reload", do("Read the config file again", s.reloadConfig))
	h("PUT /api/v1/config/autosave", withBody[autosaveBody](do("Turn autosave on or off", s.setAutosave)))
}

// autosaved wraps a handler that changes the live config: the changes run
// one at a time, each with its autosave (app.Core.Change).
func autosaved[A any](s *Server, fn func(*http.Request) (A, error)) func(*http.Request) (A, error) {
	return func(r *http.Request) (v A, err error) {
		err = s.Change(r.Context(), func() error {
			v, err = fn(r)
			return err
		})
		return v, err
	}
}

type autosaveBody struct {
	Enabled bool `json:"enabled"`
}

// setAutosave turns autosave on or off. Turning it on saves right away, so
// the file also remembers the setting; turning it off saves that too.
func (s *Server) setAutosave(r *http.Request) (configFileBody, error) {
	var b autosaveBody
	if err := decode(r, &b); err != nil {
		return configFileBody{}, err
	}
	if err := s.SetAutosave(b.Enabled); err != nil {
		return configFileBody{}, fileError(err)
	}
	return s.configFile(r)
}

// fileError is the API answer to an error of the config file.
func fileError(err error) error {
	switch {
	case errors.Is(err, app.ErrNoFile):
		return httpError{http.StatusNotFound, err.Error()}
	case errors.Is(err, config.ErrConflict):
		return httpError{http.StatusConflict, err.Error()}
	}
	return badRequest(err)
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
		return nil, fileError(app.ErrNoFile)
	}
	return s.File, nil
}

func (s *Server) configFile(*http.Request) (configFileBody, error) {
	f, err := s.file()
	if err != nil {
		return configFileBody{}, err
	}
	current, proposed, err := f.Render(s.SavedConfig())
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
	var b saveBody
	if err := decode(r, &b); err != nil {
		return configFileBody{}, err
	}
	if err := s.SaveConfig(b.Path, b.Force); err != nil {
		return configFileBody{}, fileError(err)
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
	name, data, err := f.Download(s.SavedConfig())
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
		return configFileBody{}, fileError(err)
	}
	return s.configFile(r)
}

// reloadEndpoint serves the configured HTTP reload endpoint.
func (s *Server) reloadEndpoint(w http.ResponseWriter, r *http.Request) {
	if err := s.Reload(); err != nil { //nolint:contextcheck // receivers use their own shutdown timeout
		slog.WarnContext(r.Context(), "config reload failed", "err", err)
		writeErr(w, fileError(err))
		return
	}
	slog.InfoContext(r.Context(), "config reloaded", "by", "http")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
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
