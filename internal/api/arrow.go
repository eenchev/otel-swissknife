package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// arrowReport compares the Arrow and the OTLP sizes of the same data.
type arrowReport struct {
	Rows []arrow.SizeRow `json:"rows"`
}

// arrowRoutes are the size stats of the OTel Arrow receiver and
// destinations.
func arrowRoutes(h route) {
	h("GET /api/v1/arrow", do("Get the Arrow and the OTLP payload sizes of the OTel Arrow receiver and destinations",
		arrowSizes).withQuery("signal"))
	h("DELETE /api/v1/arrow", do("Reset the OTel Arrow size stats", resetArrow))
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
	return arrowReport{Rows: arrow.Sizes.Rows(sig)}, nil
}

func resetArrow(*http.Request) (okAnswer, error) {
	arrow.Sizes.Reset()
	return okResult, nil
}
