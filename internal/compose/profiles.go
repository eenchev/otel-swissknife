package compose

import (
	"fmt"

	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
)

// profilesTemplate is a small CPU profile: two stacks over three
// functions, in the shared dictionary of the request.
func profilesTemplate(kind string) (string, error) {
	if kind != "" && kind != "cpu" {
		return "", fmt.Errorf("unknown profiles template %q (want cpu)", kind)
	}
	return `{"resourceProfiles": [{
  ` + resourceJSON + `,
  "scopeProfiles": [{
    ` + scopeJSON + `,
    "profiles": [{
      "profileId": "{{trace_id:profile}}",
      "timeUnixNano": "{{now-10s}}", "durationNano": "10000000000",
      "sampleType": {"typeStrindex": 1, "unitStrindex": 2},
      "periodType": {"typeStrindex": 1, "unitStrindex": 2}, "period": "10000000",
      "attributeIndices": [1],
      "samples": [
        {"stackIndex": 1, "values": ["30000000"]},
        {"stackIndex": 2, "values": ["10000000"]}
      ]
    }]
  }]
}],
"dictionary": {
  "stringTable": ["", "cpu", "nanoseconds", "main", "handleRequest", "parseJSON", "main.go",
    "thread.name"],
  "functionTable": [{}, {"nameStrindex": 3, "filenameStrindex": 6},
    {"nameStrindex": 4, "filenameStrindex": 6}, {"nameStrindex": 5, "filenameStrindex": 6}],
  "locationTable": [{}, {"lines": [{"functionIndex": 1, "line": "10"}]},
    {"lines": [{"functionIndex": 2, "line": "42"}]}, {"lines": [{"functionIndex": 3, "line": "7"}]}],
  "stackTable": [{}, {"locationIndices": [3, 2, 1]}, {"locationIndices": [2, 1]}],
  "attributeTable": [{}, {"keyStrindex": 7, "value": {"stringValue": "worker-{{seq}}"}}],
  "mappingTable": [{}],
  "linkTable": [{}]
}}`, nil
}

// profileTimestamps calls fn for the time of every profile and each
// sample timestamp.
func profileTimestamps(m *colprofilespb.ExportProfilesServiceRequest, fn func(*uint64)) {
	for _, rp := range m.GetResourceProfiles() {
		for _, sp := range rp.GetScopeProfiles() {
			for _, p := range sp.GetProfiles() {
				fn(&p.TimeUnixNano)
				for _, s := range p.GetSamples() {
					for i := range s.TimestampsUnixNano {
						fn(&s.TimestampsUnixNano[i])
					}
				}
			}
		}
	}
}
