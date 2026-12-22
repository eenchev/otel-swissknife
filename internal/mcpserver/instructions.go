package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// roleWait is how long a new client waits for the role of the proxy.
const roleWait = 2 * time.Second

const (
	textIntro = "These tools work on a running otel-swissknife, an OTLP proxy that shows the telemetry that " +
		"passes through it. Start with get_overview. To find data, use list_captures and get_capture_items " +
		"(the live tail of each signal is tail-traces, tail-metrics or tail-logs)."
	textMain = " This is the Main role of a distributed setup: ingestors receive and forward the telemetry, " +
		"analyzers analyze it. get_cluster shows their health and list_instances gives their ids. " +
		"The live tail is a sample that is some seconds old: create a capture to get all items that match a filter. " +
		"Results come some seconds after the traffic. " +
		"An instance argument selects one ingestor; it is necessary for a change when two or more ingestors run. " +
		"A change of settings is a new version for the instances: " +
		"get_cluster_settings and get_analyzer_settings show if each instance applied it."
	textUnknown = " When the role in get_overview is main, the proxy is the Main role of a distributed setup: " +
		"use get_cluster and list_instances, and create a capture for all items, because the live tail is a sample."
	textReadOnly = " These tools are read-only: they cannot change the proxy."
	textWrite    = " Tools that change the proxy are marked as not read-only."
)

// instructions tells an agent how to use the tools. a is the role of
// the proxy and the rights of the user.
func instructions(a access, readOnly bool) string {
	s := textIntro
	switch a.Role {
	case roleMain:
		s += textMain + a.rightsText()
	case "":
		s += textUnknown
	}
	if readOnly {
		return s + textReadOnly
	}
	return s + textWrite
}

// rightsText tells which changes the user can make on Main.
func (a access) rightsText() string {
	switch {
	case !a.Settings:
		return " The user of this server cannot change the settings of the instances (shared_storage.settings_editors " +
			"and traffic_editors of Main): the tools for that are not in the list."
	case !a.Traffic:
		return " The user of this server can publish settings, but not change receivers, switch destinations or " +
			"reload an instance (shared_storage.traffic_editors of Main)."
	}
	return ""
}

func readOnly(tools []tool) bool {
	return !slices.ContainsFunc(tools, func(t tool) bool { return t.write })
}

// role asks the proxy for its role. It is empty when the proxy does not
// answer: a client can always connect.
func (s *Server) role(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, roleWait)
	defer cancel()
	out, err := s.api.do(ctx, http.MethodGet, "/stats/overview", nil)
	if err != nil {
		return ""
	}
	var o struct {
		Role string `json:"role"`
	}
	_ = json.Unmarshal(out, &o)
	return o.Role
}

// roleInstructions gives a new client the instructions for the role that
// the proxy has at that time.
func (s *Server) roleInstructions(readOnly bool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if err != nil {
				return res, err
			}
			switch r := res.(type) {
			case *mcp.InitializeResult:
				r.Instructions = instructions(s.access(ctx), readOnly)
			case *mcp.DiscoverResult:
				r.Instructions = instructions(s.access(ctx), readOnly)
			}
			return res, nil
		}
	}
}
