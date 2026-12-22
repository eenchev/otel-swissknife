package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// arrowReport compares the Arrow and the OTLP sizes of the same data.
type arrowReport struct {
	Rows []arrow.SizeRow `json:"rows"`
	// Streams are the open and the refused streams of the receiver.
	Streams arrow.StreamReport `json:"streams"`
}

// arrowRoutes are the size stats of the OTel Arrow receiver and
// destinations.
func (s *Server) arrowRoutes(h route) {
	const why = "main has no OTel Arrow sizes: each ingestor has them in its metrics (otel_swissknife_arrow_*)"
	h("GET /api/v1/arrow", do("Get the Arrow and OTLP sizes of the OTel Arrow receiver and destinations, and its streams",
		notOnMain(s, why, arrowSizes)).withQuery("signal"))
	h("DELETE /api/v1/arrow", do("Reset the OTel Arrow size stats and the refused stream count",
		notOnMain(s, why, resetArrow)))
}

// arrowSizes takes an optional ?signal=.
func arrowSizes(r *http.Request) (arrowReport, error) {
	var sig model.Signal
	if q := r.URL.Query().Get("signal"); q != "" {
		var err error
		if sig, err = model.ParseSignal(q); err != nil {
			return arrowReport{}, badRequest(err)
		}
	}
	return arrowReport{Rows: arrow.Sizes.Rows(sig), Streams: arrow.Streams.Report()}, nil
}

func resetArrow(*http.Request) (okAnswer, error) {
	arrow.Sizes.Reset()
	arrow.Streams.ResetRefused()
	return okResult, nil
}
