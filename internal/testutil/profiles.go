package testutil

import (
	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	profilespb "go.opentelemetry.io/proto/otlp/profiles/v1development"
)

// Stack is one sample of a test profile: its frames, leaf first, and its
// value.
type Stack struct {
	Frames []string
	Value  int64
}

// Profiles makes a request with one profile of one service. sampleType is
// type/unit, for example cpu/nanoseconds. The profile id is 16 times id.
func Profiles(service, sampleType string, id byte, stacks ...Stack) *colprofilespb.ExportProfilesServiceRequest {
	d := &dict{d: &profilespb.ProfilesDictionary{
		StringTable: []string{""}, FunctionTable: []*profilespb.Function{{}},
		LocationTable: []*profilespb.Location{{}}, StackTable: []*profilespb.Stack{{}},
		AttributeTable: []*profilespb.KeyValueAndUnit{{}}, MappingTable: []*profilespb.Mapping{{}},
		LinkTable: []*profilespb.Link{{}},
	}, strs: map[string]int32{"": 0}, locs: map[string]int32{}}
	typ, unit := sampleType, ""
	for i := range sampleType {
		if sampleType[i] == '/' {
			typ, unit = sampleType[:i], sampleType[i+1:]
			break
		}
	}
	p := &profilespb.Profile{
		ProfileId:    bytesOf(id, 16),
		TimeUnixNano: 1_700_000_000_000_000_000, DurationNano: 10_000_000_000,
		SampleType:       &profilespb.ValueType{TypeStrindex: d.str(typ), UnitStrindex: d.str(unit)},
		AttributeIndices: []int32{d.attr("thread.name", "main")},
	}
	for _, s := range stacks {
		st := &profilespb.Stack{}
		for _, f := range s.Frames {
			st.LocationIndices = append(st.LocationIndices, d.loc(f))
		}
		d.d.StackTable = append(d.d.StackTable, st)
		p.Samples = append(p.Samples, &profilespb.Sample{
			StackIndex: int32(len(d.d.StackTable) - 1), Values: []int64{s.Value}, //nolint:gosec // small test data
		})
	}
	return &colprofilespb.ExportProfilesServiceRequest{
		ResourceProfiles: []*profilespb.ResourceProfiles{{
			Resource:      Resource(service),
			ScopeProfiles: []*profilespb.ScopeProfiles{{Profiles: []*profilespb.Profile{p}}},
		}},
		Dictionary: d.d,
	}
}

type dict struct {
	d    *profilespb.ProfilesDictionary
	strs map[string]int32
	locs map[string]int32
}

func (d *dict) str(s string) int32 {
	if i, ok := d.strs[s]; ok {
		return i
	}
	d.d.StringTable = append(d.d.StringTable, s)
	i := int32(len(d.d.StringTable) - 1) //nolint:gosec // small test data
	d.strs[s] = i
	return i
}

func (d *dict) attr(k, v string) int32 {
	d.d.AttributeTable = append(d.d.AttributeTable, &profilespb.KeyValueAndUnit{
		KeyStrindex: d.str(k), Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}},
	})
	return int32(len(d.d.AttributeTable) - 1) //nolint:gosec // small test data
}

// loc returns the location of a function, made on first use.
func (d *dict) loc(fn string) int32 {
	if i, ok := d.locs[fn]; ok {
		return i
	}
	d.d.FunctionTable = append(d.d.FunctionTable, &profilespb.Function{NameStrindex: d.str(fn)})
	f := int32(len(d.d.FunctionTable) - 1) //nolint:gosec // small test data
	d.d.LocationTable = append(d.d.LocationTable, &profilespb.Location{Lines: []*profilespb.Line{{FunctionIndex: f}}})
	i := int32(len(d.d.LocationTable) - 1) //nolint:gosec // small test data
	d.locs[fn] = i
	return i
}
