package config

import (
	"strings"
	"testing"
	"time"
)

func TestCluster(t *testing.T) {
	const main = "role: main\nshared_storage: {type: file, dir: d}\n"
	c, err := parse([]byte(main + "cluster: {commands: {enabled: false}, settings: {editors: [anonymous]}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	cl := c.Cluster
	if cl.StatusInterval.D() != 10*time.Second || cl.SettleTime.D() != time.Minute || cl.ShowGone.D() != time.Hour ||
		cl.Commands.PollInterval.D() != time.Second || cl.Settings.PreflightTimeout.D() != 10*time.Second {
		t.Errorf("defaults %+v", cl)
	}
	if !cl.Commands.Disabled || cl.Settings.Disabled || len(cl.Settings.Editors) != 1 {
		t.Errorf("switches %+v", cl)
	}
	for text, want := range map[string]string{
		"cluster: {status_interval: 1s}\n":                             "cluster",
		main + "cluster: {status_interval: -1s}\n":                     "negative",
		main + "cluster: {settings: {preflight_timeout: 6m}}\n":        "preflight_timeout",
		main + "cluster: {settings_editors: [anonymous]}\n":            `line 3: unknown key "settings_editors"`,
		"receivers: {grpc: {disabled: true}}\nresponse_mod: primary\n": `unknown key "disabled"; line 2: unknown key "response_mod"`,
	} {
		if _, err := parse([]byte(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", text, err, want)
		}
	}
}
