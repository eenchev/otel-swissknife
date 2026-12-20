package spanmetrics

import (
	"slices"
	"time"

	"go.yaml.in/yaml/v3"
)

type yamlDimension struct {
	Name    string  `yaml:"name,omitempty"`
	Default *string `yaml:"default,omitempty"`
	Glob    string  `yaml:"glob,omitempty"`
}

type yamlExplicit struct {
	Buckets []string `yaml:"buckets,omitempty"`
}

type yamlExponential struct {
	MaxSize int `yaml:"max_size,omitempty"`
}

type yamlHistogram struct {
	Disable     bool             `yaml:"disable,omitempty"`
	Unit        string           `yaml:"unit,omitempty"`
	Explicit    *yamlExplicit    `yaml:"explicit,omitempty"`
	Exponential *yamlExponential `yaml:"exponential,omitempty"`
	Dimensions  []yamlDimension  `yaml:"dimensions,omitempty"`
	SelfTime    bool             `yaml:"self_time,omitempty"`
}

type yamlEvents struct {
	Enabled    bool            `yaml:"enabled"`
	Dimensions []yamlDimension `yaml:"dimensions,omitempty"`
}

type yamlExemplars struct {
	Enabled         bool `yaml:"enabled"`
	MaxPerDataPoint *int `yaml:"max_per_data_point,omitempty"`
}

type yamlConnector struct {
	Namespace                    string          `yaml:"namespace,omitempty"`
	Histogram                    *yamlHistogram  `yaml:"histogram,omitempty"`
	Dimensions                   []yamlDimension `yaml:"dimensions,omitempty"`
	CallsDimensions              []yamlDimension `yaml:"calls_dimensions,omitempty"`
	ExcludeDimensions            []string        `yaml:"exclude_dimensions,omitempty"`
	Events                       *yamlEvents     `yaml:"events,omitempty"`
	Exemplars                    *yamlExemplars  `yaml:"exemplars,omitempty"`
	ResourceMetricsKeyAttributes []string        `yaml:"resource_metrics_key_attributes,omitempty"`
	IncludeInstrumentationScope  []string        `yaml:"include_instrumentation_scope,omitempty"`
	AggregationCardinalityLimit  int             `yaml:"aggregation_cardinality_limit,omitempty"`
	AddResourceAttributes        bool            `yaml:"add_resource_attributes,omitempty"`
	EnableMetricsSamplingMethod  bool            `yaml:"enable_metrics_sampling_method,omitempty"`
}

type yamlPipeline struct {
	Receivers []string `yaml:"receivers"`
	Exporters []string `yaml:"exporters"`
}

type yamlConfig struct {
	Connectors map[string]yamlConnector `yaml:"connectors"`
	Service    struct {
		Pipelines map[string]yamlPipeline `yaml:"pipelines"`
	} `yaml:"service"`
}

// YAML is the Collector config of a spanmetrics connector with the
// settings, in a traces and a metrics pipeline. Defaults are left out.
func YAML(st Settings) (string, error) {
	if _, err := st.compile(); err != nil {
		return "", err
	}
	c := yamlConnector{
		ExcludeDimensions:            st.ExcludeDimensions,
		ResourceMetricsKeyAttributes: st.ResourceMetricsKeyAttributes,
		IncludeInstrumentationScope:  st.IncludeInstrumentationScope,
		AggregationCardinalityLimit:  st.AggregationCardinalityLimit,
		AddResourceAttributes:        st.AddResourceAttributes,
		EnableMetricsSamplingMethod:  st.EnableMetricsSamplingMethod,
		Histogram:                    yamlHist(&st),
	}
	if st.Namespace != DefaultNamespace {
		c.Namespace = st.Namespace
	}
	c.Dimensions, c.CallsDimensions = yamlDims(st.Dimensions), yamlDims(st.CallsDimensions)
	if st.Events.Enabled {
		c.Events = &yamlEvents{Enabled: true, Dimensions: yamlDims(st.Events.Dimensions)}
	}
	if st.Exemplars.Enabled {
		c.Exemplars = &yamlExemplars{Enabled: true}
		if *st.Exemplars.MaxPerDataPoint != DefaultExemplars {
			c.Exemplars.MaxPerDataPoint = st.Exemplars.MaxPerDataPoint
		}
	}
	var cfg yamlConfig
	cfg.Connectors = map[string]yamlConnector{"spanmetrics": c}
	cfg.Service.Pipelines = map[string]yamlPipeline{
		"traces":  {Receivers: []string{"otlp"}, Exporters: []string{"spanmetrics"}},
		"metrics": {Receivers: []string{"spanmetrics"}, Exporters: []string{"otlp"}},
	}
	b, err := yaml.Marshal(cfg)
	return string(b), err
}

// yamlHist is the histogram block, or nil when all is default.
func yamlHist(st *Settings) *yamlHistogram {
	h := &yamlHistogram{
		Disable: st.Histogram.Disable, SelfTime: st.Histogram.SelfTime, Dimensions: yamlDims(st.Histogram.Dimensions),
	}
	if st.Histogram.Unit != UnitMs {
		h.Unit = st.Histogram.Unit
	}
	switch {
	case st.Histogram.Type == Exponential:
		h.Exponential = &yamlExponential{MaxSize: st.Histogram.MaxSize}
	case len(st.Histogram.Buckets) > 0 && !slices.Equal(st.bounds(), defaultBounds(st)):
		h.Explicit = &yamlExplicit{}
		for _, b := range st.Histogram.Buckets {
			h.Explicit.Buckets = append(h.Explicit.Buckets, durationText(b*st.unitMs()))
		}
	}
	if !h.Disable && !h.SelfTime && h.Unit == "" && h.Explicit == nil && h.Exponential == nil && len(h.Dimensions) == 0 {
		return nil
	}
	return h
}

func yamlDims(ds []Dimension) []yamlDimension {
	out := make([]yamlDimension, 0, len(ds))
	for _, d := range ds {
		out = append(out, yamlDimension(d))
	}
	return out
}

// defaultBounds are the default buckets in the unit.
func defaultBounds(st *Settings) []float64 {
	d := *st
	d.Histogram.Buckets = nil
	return d.bounds()
}

// durationText writes milliseconds as a Go duration, such as 1.4s.
func durationText(ms float64) string {
	return time.Duration(ms * float64(time.Millisecond)).String()
}
