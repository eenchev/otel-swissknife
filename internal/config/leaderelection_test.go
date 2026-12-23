package config

import (
	"strings"
	"testing"
	"time"
)

func TestLeaderElection(t *testing.T) {
	const main = "role: main\n" + shared
	c, err := parse([]byte(main + "cluster: {leader_election: {enabled: true}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if l := c.Cluster.LeaderElection; l.CheckInterval.D() != 2*time.Second || l.CheckTimeout.D() != time.Second ||
		l.FailureThreshold != 3 || l.Standby.Status != 503 || l.Standby.ContentType != "text/html; charset=utf-8" ||
		l.Standby.Page != "" || l.PodLabel != "" {
		t.Errorf("defaults: %+v", l)
	}
	for yaml, want := range map[string]string{
		main + "cluster: {leader_election: {enabled: true, check_interval: 100ms}}\n":     "check_interval",
		main + "cluster: {leader_election: {enabled: true, check_interval: 2m}}\n":        "check_interval",
		main + "cluster: {leader_election: {enabled: true, check_timeout: 2s}}\n":         "check_timeout",
		main + "cluster: {leader_election: {enabled: true, check_timeout: 10ms}}\n":       "check_timeout",
		main + "cluster: {leader_election: {enabled: true, failure_threshold: 1}}\n":      "failure_threshold",
		main + "cluster: {leader_election: {enabled: true, failure_threshold: 21}}\n":     "failure_threshold",
		main + "cluster: {leader_election: {enabled: true, standby: {status: 99}}}\n":     "standby.status",
		main + "cluster: {leader_election: {enabled: true, standby: {status: 600}}}\n":    "standby.status",
		main + "cluster: {leader_election: {enabled: true, pod_label: 'a b'}}\n":          "pod_label",
		"cluster: {leader_election: {enabled: true}}\n":                                   "leader_election",
		"role: ingestor\n" + shared + "cluster: {leader_election: {enabled: true}}\n":     "leader_election",
		"role: analyzer\n" + shared + "cluster: {leader_election: {pod_label: leader}}\n": "leader_election",
	} {
		if _, err := parse([]byte(yaml)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error about %s", yaml, err, want)
		}
	}
	good := main + "cluster: {leader_election: {enabled: true, check_interval: 5s, check_timeout: 2s, failure_threshold: 2," +
		" pod_label: example.com/leader, standby: {status: 200, page: hi, content_type: text/plain}}}\n"
	if _, err := parse([]byte(good)); err != nil {
		t.Error(err)
	}
}
