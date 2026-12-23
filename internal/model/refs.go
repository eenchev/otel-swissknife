package model

import (
	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	profilespb "go.opentelemetry.io/proto/otlp/profiles/v1development"
	"google.golang.org/protobuf/proto"
)

// Unmarshal decodes a protobuf export request into the empty msg, with
// ResolveRefs.
func Unmarshal(raw []byte, msg proto.Message) error {
	if fastUnmarshal(raw, msg) {
		return nil
	}
	if err := proto.Unmarshal(raw, msg); err != nil {
		return err
	}
	ResolveRefs(msg)
	return nil
}

// ResolveRefs puts the strings in the attributes of a profiles request. A
// sender such as the Collector writes the keys and the string values of the
// resource and scope attributes as references to the string table of the
// request (OTLP 1.10). A reference out of range becomes an empty string.
// Other requests have no references.
func ResolveRefs(msg proto.Message) {
	m, ok := msg.(*colprofilespb.ExportProfilesServiceRequest)
	if !ok {
		return
	}
	d := m.GetDictionary()
	for _, rp := range m.GetResourceProfiles() {
		resolveAttrs(d, rp.GetResource().GetAttributes())
		for _, sp := range rp.GetScopeProfiles() {
			resolveAttrs(d, sp.GetScope().GetAttributes())
		}
	}
	for _, a := range d.GetAttributeTable() {
		resolveValue(d, a.GetValue())
	}
}

func resolveAttrs(d *profilespb.ProfilesDictionary, kvs []*commonpb.KeyValue) {
	for _, kv := range kvs {
		if kv.KeyStrindex != 0 {
			kv.Key, kv.KeyStrindex = dictString(d, kv.KeyStrindex), 0
		}
		resolveValue(d, kv.GetValue())
	}
}

func resolveValue(d *profilespb.ProfilesDictionary, v *commonpb.AnyValue) {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValueStrindex:
		v.Value = &commonpb.AnyValue_StringValue{StringValue: dictString(d, x.StringValueStrindex)}
	case *commonpb.AnyValue_KvlistValue:
		resolveAttrs(d, x.KvlistValue.GetValues())
	case *commonpb.AnyValue_ArrayValue:
		for _, e := range x.ArrayValue.GetValues() {
			resolveValue(d, e)
		}
	}
}
