package api

import (
	"net/http"
	"time"

	"github.com/eenchev/otel-swissknife/internal/arrow"
)

// arrowRoutes are the size stats of the OTel Arrow receiver and
// destinations: of this process, or on Main of all ingestors.
func (s *Server) arrowRoutes(h route) {
	h("GET /api/v1/arrow", do("Get the Arrow and OTLP sizes of the OTel Arrow receiver and destinations, and its streams",
		s.arrowSizes).withQuery("signal"))
	h("DELETE /api/v1/arrow", do("Reset the OTel Arrow size stats and the refused stream count", s.resetArrow))
}

// arrowSizes takes an optional ?signal=.
func (s *Server) arrowSizes(r *http.Request) (arrow.Report, error) {
	sig, err := signalQuery(r)
	if err != nil {
		return arrow.Report{}, err
	}
	if s.isMain() {
		return s.Live.Arrow(r.Context(), sig)
	}
	return arrow.ReportOf(sig), nil
}

func (s *Server) resetArrow(r *http.Request) (okAnswer, error) {
	if s.isMain() {
		return s.mainReset(r, func(actor string) error { return s.Live.ResetArrow(r.Context(), actor, time.Now()) })
	}
	arrow.Reset()
	return okResult, nil
}
