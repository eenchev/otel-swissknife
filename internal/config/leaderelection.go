package config

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// LeaderElection runs more than one replica of Main: one leads, the others
// wait (docs/high-availability.md). Only the main role uses it.
type LeaderElection struct {
	Enabled bool `yaml:"enabled,omitempty" json:"enabled"`
	// CheckInterval is how often the leader renews its lease, and how often
	// a standby looks at it (default 2s).
	CheckInterval Duration `yaml:"check_interval,omitempty" json:"check_interval,omitempty"`
	// CheckTimeout is how long one read or write of the lease can take
	// (default 1s).
	CheckTimeout Duration `yaml:"check_timeout,omitempty" json:"check_timeout,omitempty"`
	// FailureThreshold is how many checks in a row the leader must miss
	// before a standby replaces it (default 3).
	FailureThreshold int `yaml:"failure_threshold,omitempty" json:"failure_threshold,omitempty"`
	// Standby is the answer of a standby on the UI address.
	Standby StandbyPage `yaml:"standby,omitempty" json:"standby"`
	// PodLabel is a label that the leader sets to "true" on its own
	// Kubernetes pod, and that a standby removes: a Service with this label
	// in its selector sends only to the leader. Empty: off.
	PodLabel string `yaml:"pod_label,omitempty" json:"pod_label,omitempty"`
}

// StandbyPage is what a standby answers in place of the UI.
type StandbyPage struct {
	// Status is the HTTP status code (default 503).
	Status int `yaml:"status,omitempty" json:"status,omitempty"`
	// Page is the body; empty is a short HTML page.
	Page string `yaml:"page,omitempty" json:"page,omitempty"`
	// ContentType of Page (default text/html; charset=utf-8).
	ContentType string `yaml:"content_type,omitempty" json:"content_type,omitempty"`
}

// labelKey is the form of a Kubernetes label key: an optional DNS prefix
// and a name.
var labelKey = regexp.MustCompile(`^([a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?/)?` +
	`[A-Za-z0-9]([A-Za-z0-9_.-]{0,61}[A-Za-z0-9])?$`)

// validate sets the defaults and checks the settings of the election.
func (l *LeaderElection) validate() error {
	if !l.Enabled {
		return nil
	}
	orDefault(&l.CheckInterval, Duration(2*time.Second))
	orDefault(&l.CheckTimeout, Duration(time.Second))
	orDefault(&l.FailureThreshold, 3)
	orDefault(&l.Standby.Status, 503)
	l.Standby.ContentType = cmp.Or(l.Standby.ContentType, "text/html; charset=utf-8")
	switch {
	case l.CheckInterval.D() < 500*time.Millisecond || l.CheckInterval.D() > time.Minute:
		return errors.New("cluster.leader_election.check_interval must be from 500ms to 1m")
	case l.CheckTimeout.D() < 100*time.Millisecond || l.CheckTimeout >= l.CheckInterval:
		return errors.New("cluster.leader_election.check_timeout must be from 100ms to less than check_interval")
	case l.FailureThreshold < 2 || l.FailureThreshold > 20:
		// With 1, one slow renewal would end the term of the leader.
		return errors.New("cluster.leader_election.failure_threshold must be from 2 to 20")
	case l.Standby.Status < 200 || l.Standby.Status > 599:
		return errors.New("cluster.leader_election.standby.status must be an HTTP status code from 200 to 599")
	case l.PodLabel != "" && !labelKey.MatchString(l.PodLabel):
		return fmt.Errorf("cluster.leader_election.pod_label: %q is not a Kubernetes label key", l.PodLabel)
	}
	return nil
}
