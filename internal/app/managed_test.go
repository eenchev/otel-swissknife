package app

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

func remoteSettings(t *testing.T, text string) config.DesiredSettings {
	t.Helper()
	d, err := config.ParseRemote([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// remoteCore is a standalone core that started from a config file.
func remoteCore(t *testing.T, file string) *Core {
	t.Helper()
	c := newCore(t)
	t.Cleanup(func() { c.Receivers.Close(t.Context()); model.SetServiceAttributes(nil) })
	path := c.File.Status().Path
	if err := os.WriteFile(path, []byte("receivers: {grpc: {disabled: true}, http: {disabled: true}}\n"+file), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.Reload(); err != nil {
		t.Fatal(err)
	}
	return c
}

func onDisk(t *testing.T, c *Core) string {
	t.Helper()
	b, err := os.ReadFile(c.File.Status().Path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A config of the OpAMP server applies on top of the config file, all or
// nothing. A section that goes away goes back to the file, and the changes
// of a user in the other sections stay.
func TestApplyRemote(t *testing.T) {
	c := remoteCore(t, "limits: {max_attributes: 3}\n")
	const chain = "processors: [{name: a, type: transform, signal: traces, statements: ['set(attributes[\"a\"], \"b\")']}]\n"
	if err := c.ApplyRemote(remoteSettings(t, "response_mode: async\nlimits: {max_attributes: 9}\n"+chain)); err != nil {
		t.Fatal(err)
	}
	live := c.LiveConfig()
	if live.ResponseMode != "async" || live.Limits.MaxAttributes != 9 || len(live.Processors) != 1 {
		t.Errorf("live %+v", live)
	}
	if err := c.Unmanaged("limits"); !errors.As(err, new(ManagedError)) || !strings.Contains(err.Error(), "managed by OpAMP") {
		t.Errorf("limits: %v", err)
	}
	if err := c.Unmanaged("sampling"); err != nil {
		t.Errorf("sampling is not managed: %v", err)
	}

	// A bad config changes nothing.
	bad := remoteSettings(t, "limits: {max_attributes: 1}\nprocessors: [{name: a, type: transform, signal: traces, statements: ['set((']}]\n")
	if err := c.ApplyRemote(bad); err == nil {
		t.Fatal("a bad processor is applied")
	}
	if l := c.LiveConfig(); l.Limits.MaxAttributes != 9 || len(l.Processors) != 1 || len(c.Managed()) != 3 {
		t.Errorf("after a bad config: %+v, managed %v", l, c.Managed())
	}

	// A user changes the duplicate detector: the next config keeps it.
	c.P.Dups.SetSettings(config.Duplicates{Window: config.Duration(7e9)})
	if err := c.ApplyRemote(remoteSettings(t, "response_mode: async\n")); err != nil {
		t.Fatal(err)
	}
	if l := c.LiveConfig(); l.Limits.MaxAttributes != 3 || len(l.Processors) != 0 || l.Duplicates.Window != config.Duration(7e9) {
		t.Errorf("after a config without limits: %+v", l)
	}
	if err := c.Unmanaged("limits"); err != nil {
		t.Error(err)
	}
	if err := c.ApplyRemote(config.DesiredSettings{}); err != nil {
		t.Fatal(err)
	}
	if l := c.LiveConfig(); l.ResponseMode != config.ModePrimary || len(c.Managed()) != 0 {
		t.Errorf("after an empty config: %s, managed %v", l.ResponseMode, c.Managed())
	}
}

// The config of the OpAMP server never goes to the config file, and a
// reload keeps it on top.
func TestRemoteIsNotSaved(t *testing.T) {
	c := remoteCore(t, "response_mode: primary\nduplicates: {window: 5s}\n")
	if err := c.SetAutosave(true); err != nil {
		t.Fatal(err)
	}
	if err := c.ApplyRemote(remoteSettings(t, "response_mode: async\n")); err != nil {
		t.Fatal(err)
	}
	if err := c.Change(t.Context(), func() error {
		c.P.Dups.SetSettings(config.Duplicates{Window: config.Duration(8e9)})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if s := onDisk(t, c); strings.Contains(s, "async") || !strings.Contains(s, "8s") {
		t.Errorf("autosaved file:\n%s", s)
	}
	if err := c.SaveConfig("", false); err != nil {
		t.Fatal(err)
	}
	if s := onDisk(t, c); strings.Contains(s, "async") {
		t.Errorf("saved file:\n%s", s)
	}
	if err := c.Reload(); err != nil {
		t.Fatal(err)
	}
	if l := c.LiveConfig(); l.ResponseMode != "async" || l.Duplicates.Window != config.Duration(8e9) {
		t.Errorf("after a reload: %s, window %v", l.ResponseMode, l.Duplicates.Window)
	}
}
