package spanmetrics

import (
	"slices"
	"time"

	"go.yaml.in/yaml/v3"
)

type yamlDimension struct {
	Name    string  `yaml:"name"`
	Default *string `yaml:"default,omitempty"`
}

type yamlExplicit struct {
	Buckets []string `yaml:"buckets,omitempty"`
}

type yamlExponential struct {
	MaxSize int `yaml:"max_size,omitempty"`
}

type yamlHistogram struct {
	Unit        string           `yaml:"unit,omitempty"`
	Explicit    *yamlExplicit    `yaml:"explicit,omitempty"`
	Exponential *yamlExponential `yaml:"exponential,omitempty"`
}

type yamlConnector struct {
	Namespace                    string          `yaml:"namespace,omitempty"`
	Histogram                    *yamlHistogram  `yaml:"histogram,omitempty"`
	Dimensions                   []yamlDimension `yaml:"dimensions,omitempty"`
	ExcludeDimensions            []string        `yaml:"exclude_dimensions,omitempty"`
	ResourceMetricsKeyAttributes []string        `yaml:"resource_metrics_key_attributes,omitempty"`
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
	if err := st.normalize(); err != nil {
		return "", err
	}
	c := yamlConnector{
		ExcludeDimensions:            st.ExcludeDimensions,
		ResourceMetricsKeyAttributes: st.ResourceMetricsKeyAttributes,
		Histogram:                    yamlHist(&st),
	}
	if st.Namespace != DefaultNamespace {
		c.Namespace = st.Namespace
	}
	for _, d := range st.Dimensions {
		c.Dimensions = append(c.Dimensions, yamlDimension(d))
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
	h := &yamlHistogram{}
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
	if *h == (yamlHistogram{}) {
		return nil
	}
	return h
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
