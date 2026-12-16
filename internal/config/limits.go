package config

import "fmt"

// Limits are the limits of the backends behind the proxy. The checks flag
// data that goes over a limit before the backend rejects it. A zero value
// turns that limit check off.
type Limits struct {
	// MaxRequestSize is the largest uncompressed export request.
	MaxRequestSize ByteSize `yaml:"max_request_size,omitempty" json:"max_request_size,omitempty"`
	// MaxAttributeNameLength is the longest attribute key, in bytes.
	MaxAttributeNameLength int `yaml:"max_attribute_name_length,omitempty" json:"max_attribute_name_length,omitempty"`
	// MaxAttributeValueLength is the longest string or bytes value.
	MaxAttributeValueLength int `yaml:"max_attribute_value_length,omitempty" json:"max_attribute_value_length,omitempty"`
	// MaxAttributes is the most attributes on a resource, span or log.
	MaxAttributes int `yaml:"max_attributes,omitempty" json:"max_attributes,omitempty"`
	// MaxMetricLabels is the most attributes on a metric data point.
	MaxMetricLabels int `yaml:"max_metric_labels,omitempty" json:"max_metric_labels,omitempty"`
	// MaxLogBodySize is the largest log record body.
	MaxLogBodySize ByteSize `yaml:"max_log_body_size,omitempty" json:"max_log_body_size,omitempty"`
}

// Validate rejects negative limits.
func (l Limits) Validate() error {
	for _, f := range []struct {
		name string
		v    int64
	}{
		{"max_request_size", int64(l.MaxRequestSize)},
		{"max_attribute_name_length", int64(l.MaxAttributeNameLength)},
		{"max_attribute_value_length", int64(l.MaxAttributeValueLength)},
		{"max_attributes", int64(l.MaxAttributes)},
		{"max_metric_labels", int64(l.MaxMetricLabels)},
		{"max_log_body_size", int64(l.MaxLogBodySize)},
	} {
		if f.v < 0 {
			return fmt.Errorf("limits.%s must be 0 (off) or more, got %d", f.name, f.v)
		}
	}
	return nil
}
