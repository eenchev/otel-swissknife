package confval

import (
	"encoding/json"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestDisabled(t *testing.T) {
	type part struct {
		Disabled Disabled `json:"enabled" yaml:"enabled"`
	}
	for text, off := range map[string]Disabled{
		"{}": false, `{"enabled":true}`: false, `{"enabled":false}`: true, `{"enabled":null}`: false,
	} {
		var j, y part
		if err := json.Unmarshal([]byte(text), &j); err != nil || j.Disabled != off {
			t.Errorf("JSON %s: %+v %v", text, j, err)
		}
		if err := yaml.Unmarshal([]byte(text), &y); err != nil || y.Disabled != off {
			t.Errorf("YAML %s: %+v %v", text, y, err)
		}
	}
	var bad part
	if json.Unmarshal([]byte(`{"enabled":"x"}`), &bad) == nil || yaml.Unmarshal([]byte("enabled: x"), &bad) == nil {
		t.Error("a text is not a switch")
	}
	if b, err := json.Marshal(part{Disabled: true}); err != nil || string(b) != `{"enabled":false}` {
		t.Errorf("JSON off: %s %v", b, err)
	}
	if b, err := yaml.Marshal(part{}); err != nil || string(b) != "enabled: true\n" {
		t.Errorf("YAML on: %s %v", b, err)
	}
}
