package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/ingest"
)

// ingestRoutes are the counters of the distributed ingestion role
// (docs/ingest.md).
func ingestRoutes(h route) {
	h("GET /api/v1/ingest", do("Get the ingest role and the counters of the ingestion boundary, the publisher and "+
		"the worker: published and failed events by source protocol, duplicates, archive writes and commits",
		ingestStatus))
}

func ingestStatus(*http.Request) (ingest.Status, error) { return ingest.Stats.Status(), nil }
