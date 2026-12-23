package confval

import (
	"encoding/json"

	"go.yaml.in/yaml/v3"
)

// Disabled is a switch that is on by default. The config file and the API
// write it as "enabled": true in place of a zero Disabled.
type Disabled bool

// MarshalJSON writes the value of "enabled".
func (d Disabled) MarshalJSON() ([]byte, error) { return json.Marshal(!bool(d)) }

// UnmarshalJSON reads the value of "enabled".
func (d *Disabled) UnmarshalJSON(b []byte) error {
	on := true // null: the default
	if err := json.Unmarshal(b, &on); err != nil {
		return err
	}
	*d = Disabled(!on)
	return nil
}

// MarshalYAML writes the value of "enabled".
func (d Disabled) MarshalYAML() (any, error) { return !bool(d), nil }

// UnmarshalYAML reads the value of "enabled".
func (d *Disabled) UnmarshalYAML(n *yaml.Node) error {
	on := true
	if err := n.Decode(&on); err != nil {
		return err
	}
	*d = Disabled(!on)
	return nil
}
