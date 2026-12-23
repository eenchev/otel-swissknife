package selftel

import (
	"github.com/eenchev/otel-swissknife/internal/opstat"
)

// StorageFamilies count the requests of this process to the shared
// storage (docs/shared-storage.md).
func StorageFamilies() []*Family {
	pts := opstat.Storage.Points()
	bytes := &Family{
		Name: "otel_swissknife_shared_storage_bytes_total", Counter: true,
		Help: "Object bytes that the process read from and wrote to the shared storage.",
	}
	bytes.add(float64(opstat.StorageRead.Load()), "direction", "read")
	bytes.add(float64(opstat.StorageWritten.Load()), "direction", "written")
	flight := &Family{
		Name: "otel_swissknife_shared_storage_in_flight_requests", Help: "Shared-storage requests that run now.",
	}
	flight.add(float64(opstat.StorageInFlight.Load()))
	return []*Family{
		counts("otel_swissknife_shared_storage_requests_total", "Requests to the shared storage, by operation and result "+
			"(ok, not_found, conflict, canceled or error). not_found and conflict are normal answers.",
			pts, "op", "result"),
		durations("otel_swissknife_shared_storage_request_duration_seconds",
			"Duration of the requests to the shared storage, by operation.", pts, "op"),
		bytes, flight,
	}
}

// ControlFamilies count the control plane of a distributed process: its
// periodic tasks, the commands of Main and the settings.
func ControlFamilies() []*Family {
	tasks := opstat.Tasks.Points()
	last := &Family{
		Name: "otel_swissknife_control_task_last_success_timestamp_seconds",
		Help: "Time of the last good run of each periodic task (Unix seconds).",
	}
	for _, p := range tasks {
		if p.Labels[1] == opstat.OK {
			last.add(float64(p.Last.UnixMilli())/1000, "task", p.Labels[0])
		}
	}
	cmds := opstat.Commands.Points()
	return []*Family{
		counts("otel_swissknife_control_tasks_total", "Runs of the periodic tasks of the process, by task and result.",
			tasks, "task", "result"),
		durations("otel_swissknife_control_task_duration_seconds", "Duration of the periodic tasks, by task.", tasks, "task"),
		last,
		counts("otel_swissknife_control_commands_total", "Commands of Main by kind and status: sent on Main, run on the "+
			"ingestors and the analyzers.", cmds, "kind", "status"),
		durations("otel_swissknife_control_command_duration_seconds", "Duration of the commands, by kind. On Main it has "+
			"the wait for the answer.", cmds, "kind"),
		counts("otel_swissknife_control_preflights_total", "Settings candidates of Main that the process checked, by result.",
			opstat.Preflights.Points(), "result"),
		counts("otel_swissknife_control_settings_publishes_total", "Settings that Main published, by role and result.",
			opstat.Publishes.Points(), "role", "result"),
	}
}

// APIFamilies count the requests to the HTTP API.
func APIFamilies() []*Family {
	pts := opstat.API.Points()
	return []*Family{
		counts("otel_swissknife_api_requests_total", "Requests to the HTTP API, by area (the first part of the path after "+
			"/api/v1/), method and status code.", pts, "area", "method", "code"),
		durations("otel_swissknife_api_request_duration_seconds", "Duration of the requests to the HTTP API, by area. "+
			"An item stream is the area stream: it is open for as long as its page.", pts, "area"),
	}
}

// counts makes a counter of the points, with the names of their labels.
func counts(name, help string, pts []opstat.Point, labels ...string) *Family {
	f := &Family{Name: name, Counter: true, Help: help}
	for _, p := range pts {
		ls := make([]string, 0, 2*len(labels))
		for i, l := range labels {
			ls = append(ls, l, p.Labels[i])
		}
		f.add(float64(p.Count), ls...)
	}
	return f
}

// durations makes a histogram by the first label of the points.
func durations(name, help string, pts []opstat.Point, label string) *Family {
	f := &Family{Name: name, Help: help, Hists: []HistSample{}}
	for _, p := range pts { // sorted: the same first label is together
		n := len(f.Hists)
		if n == 0 || f.Hists[n-1].Labels[1] != p.Labels[0] {
			f.Hists = append(f.Hists, HistSample{
				Labels: []string{label, p.Labels[0]}, Bounds: opstat.Bounds, Counts: make([]uint64, len(p.Buckets)),
			})
			n++
		}
		h := &f.Hists[n-1]
		for i, c := range p.Buckets {
			h.Counts[i] += c
		}
		h.Count, h.Sum = h.Count+p.Count, h.Sum+p.Sum
	}
	return f
}
