package model

import (
	"cmp"
	"slices"

	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	profilespb "go.opentelemetry.io/proto/otlp/profiles/v1development"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

// A profile item is one Profile message: one sample type (cpu,
// alloc_space, ...) of one resource and scope. Its strings, attributes,
// stacks and functions live in the request's shared dictionary.

// WalkProfiles calls fn for every profile of the request.
func WalkProfiles(req *colprofilespb.ExportProfilesServiceRequest, fn func(*View)) {
	d := req.GetDictionary()
	for _, rp := range req.GetResourceProfiles() {
		for _, sp := range rp.GetScopeProfiles() {
			for _, p := range sp.GetProfiles() {
				typ := dictString(d, p.GetSampleType().GetTypeStrindex())
				unit := dictString(d, p.GetSampleType().GetUnitStrindex())
				name := typ
				if unit != "" {
					name += "/" + unit
				}
				fn(&View{
					Signal:   Profiles,
					Resource: rp.GetResource(),
					Scope:    sp.GetScope(),
					Name:     name,
					Type:     typ,
					Attrs:    dictAttrs(d, p.GetAttributeIndices()),
					profile:  p,
					dict:     d,
				})
			}
		}
	}
}

// CountProfiles returns the number of profiles.
func CountProfiles(req *colprofilespb.ExportProfilesServiceRequest) (n int) {
	for _, rp := range req.GetResourceProfiles() {
		for _, sp := range rp.GetScopeProfiles() {
			n += len(sp.GetProfiles())
		}
	}
	return n
}

// at returns s[i], or the zero value when i is out of range.
func at[T any](s []T, i int32) T {
	var zero T
	if i < 0 || int(i) >= len(s) {
		return zero
	}
	return s[i]
}

func dictString(d *profilespb.ProfilesDictionary, i int32) string { return at(d.GetStringTable(), i) }

// dictAttrs resolves attribute indices into plain key-value pairs.
func dictAttrs(d *profilespb.ProfilesDictionary, idx []int32) []*commonpb.KeyValue {
	if len(idx) == 0 {
		return nil
	}
	out := make([]*commonpb.KeyValue, 0, len(idx))
	for _, i := range idx {
		if a := at(d.GetAttributeTable(), i); a != nil {
			out = append(out, &commonpb.KeyValue{Key: dictString(d, a.GetKeyStrindex()), Value: a.GetValue()})
		}
	}
	return out
}

// Profile returns the profile of a profiles view (nil otherwise).
func (v *View) Profile() *profilespb.Profile { return v.profile }

// Functions returns the distinct function names in the stacks of a
// profile's samples.
func (v *View) Functions() []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range v.profile.GetSamples() {
		for _, li := range at(v.dict.GetStackTable(), s.GetStackIndex()).GetLocationIndices() {
			for _, ln := range at(v.dict.GetLocationTable(), li).GetLines() {
				name := v.funcName(ln.GetFunctionIndex())
				if name != "" && !seen[name] {
					seen[name] = true
					out = append(out, name)
				}
			}
		}
	}
	return out
}

func (v *View) funcName(i int32) string {
	return dictString(v.dict, at(v.dict.GetFunctionTable(), i).GetNameStrindex())
}

// sampleValue is the first value of a sample, or its count of timestamps
// when it has no values.
func sampleValue(s *profilespb.Sample) int64 {
	if vs := s.GetValues(); len(vs) > 0 {
		return vs[0]
	}
	return int64(len(s.GetTimestampsUnixNano()))
}

// UnknownFunction names a frame without a function name.
const UnknownFunction = "(unknown)"

// AddFunctionValues adds the value of each sample to self of its leaf
// function and to total of each distinct function in its stack. total
// can be nil.
func (v *View) AddFunctionValues(self, total map[string]int64) {
	for _, s := range v.profile.GetSamples() {
		locs := at(v.dict.GetStackTable(), s.GetStackIndex()).GetLocationIndices()
		val := sampleValue(s)
		seen := map[string]bool{}
		for i, li := range locs {
			lines := at(v.dict.GetLocationTable(), li).GetLines()
			if len(lines) == 0 {
				lines = []*profilespb.Line{{}}
			}
			// location_indices[0] is the leaf; lines[0] is its innermost
			// (inlined) frame.
			for j, ln := range lines {
				name := v.funcName(ln.GetFunctionIndex())
				if name == "" {
					name = UnknownFunction
				}
				if i == 0 && j == 0 {
					self[name] += val
				}
				if total != nil && !seen[name] {
					seen[name] = true
					total[name] += val
				}
			}
		}
	}
}

// topFunctions are the leaf functions with the highest self value.
func (v *View) topFunctions(n int) []map[string]any {
	self := map[string]int64{}
	v.AddFunctionValues(self, nil)
	type fv struct {
		name string
		val  int64
	}
	list := make([]fv, 0, len(self))
	for k, val := range self {
		list = append(list, fv{k, val})
	}
	slices.SortFunc(list, func(a, b fv) int { return cmp.Or(cmp.Compare(b.val, a.val), cmp.Compare(a.name, b.name)) })
	out := make([]map[string]any, 0, min(n, len(list)))
	for _, f := range list[:min(n, len(list))] {
		out = append(out, map[string]any{"function": f.name, "self": f.val})
	}
	return out
}

// profileMap renders a profile as a JSON-friendly map.
func (v *View) profileMap() map[string]any {
	p, d := v.profile, v.dict
	var total int64
	for _, s := range p.GetSamples() {
		total += sampleValue(s)
	}
	return map[string]any{
		keyProfileID:  hexID(p.GetProfileId()),
		keyTime:       ts(p.GetTimeUnixNano()),
		"duration_ms": float64(p.GetDurationNano()) / 1e6,
		"sample_type": map[string]any{
			"type": dictString(d, p.GetSampleType().GetTypeStrindex()),
			"unit": dictString(d, p.GetSampleType().GetUnitStrindex()),
		},
		"period_type": map[string]any{
			"type": dictString(d, p.GetPeriodType().GetTypeStrindex()),
			"unit": dictString(d, p.GetPeriodType().GetUnitStrindex()),
		},
		"period":                   p.GetPeriod(),
		"samples":                  len(p.GetSamples()),
		"total":                    total,
		"top_functions":            v.topFunctions(topFunctionCount),
		keyAttributes:              AttrsToMap(v.Attrs),
		"original_payload_format":  p.GetOriginalPayloadFormat(),
		"original_payload_bytes":   len(p.GetOriginalPayload()),
		"dropped_attributes_count": p.GetDroppedAttributesCount(),
	}
}

const (
	keyProfileID     = "profile_id"
	topFunctionCount = 10
)

// ProfileID returns the hex profile id of a profiles view.
func (v *View) ProfileID() string { return hexID(v.profile.GetProfileId()) }

// buildProfiles regroups profiles into one request. Profiles that come
// from different requests have different dictionaries: those are merged.
func buildProfiles(views []*View) proto.Message {
	out := &colprofilespb.ExportProfilesServiceRequest{}
	byDict := map[*profilespb.ProfilesDictionary][]*View{}
	var order []*profilespb.ProfilesDictionary
	for _, v := range views {
		if _, ok := byDict[v.dict]; !ok {
			order = append(order, v.dict)
		}
		byDict[v.dict] = append(byDict[v.dict], v)
	}
	for _, d := range order {
		req := &colprofilespb.ExportProfilesServiceRequest{Dictionary: d}
		group(byDict[d],
			func(r *resourcepb.Resource) *profilespb.ResourceProfiles {
				return push(&req.ResourceProfiles, &profilespb.ResourceProfiles{Resource: r})
			},
			func(rp *profilespb.ResourceProfiles, sc *commonpb.InstrumentationScope) *profilespb.ScopeProfiles {
				return push(&rp.ScopeProfiles, &profilespb.ScopeProfiles{Scope: sc})
			},
			func(sp *profilespb.ScopeProfiles, v *View) { sp.Profiles = append(sp.Profiles, v.profile) })
		mergeProfiles(out, req)
	}
	return out
}

// mergeProfiles appends the profiles of src to dst. When the two have
// different dictionaries, src's tables are appended to a copy of dst's
// and copies of src's profiles get their indices moved. src is not
// changed.
func mergeProfiles(dst, src *colprofilespb.ExportProfilesServiceRequest) {
	switch {
	case len(src.GetResourceProfiles()) == 0:
		return
	case dst.Dictionary == nil || dst.Dictionary == src.Dictionary || len(dst.ResourceProfiles) == 0:
		dst.Dictionary = src.Dictionary
		dst.ResourceProfiles = append(dst.ResourceProfiles, src.ResourceProfiles...)
		return
	}
	off := offsetsOf(dst.Dictionary)
	add, _ := proto.Clone(src).(*colprofilespb.ExportProfilesServiceRequest)
	off.shiftDict(add.GetDictionary())
	for _, rp := range add.GetResourceProfiles() {
		for _, sp := range rp.GetScopeProfiles() {
			for _, p := range sp.GetProfiles() {
				off.shiftProfile(p)
			}
		}
	}
	dst.Dictionary = appendDict(dst.Dictionary, add.GetDictionary())
	dst.ResourceProfiles = append(dst.ResourceProfiles, add.GetResourceProfiles()...)
}

// appendDict returns a new dictionary with the tables of a and then b.
func appendDict(a, b *profilespb.ProfilesDictionary) *profilespb.ProfilesDictionary {
	return &profilespb.ProfilesDictionary{
		MappingTable:   slices.Concat(a.GetMappingTable(), b.GetMappingTable()),
		LocationTable:  slices.Concat(a.GetLocationTable(), b.GetLocationTable()),
		FunctionTable:  slices.Concat(a.GetFunctionTable(), b.GetFunctionTable()),
		LinkTable:      slices.Concat(a.GetLinkTable(), b.GetLinkTable()),
		StringTable:    slices.Concat(a.GetStringTable(), b.GetStringTable()),
		AttributeTable: slices.Concat(a.GetAttributeTable(), b.GetAttributeTable()),
		StackTable:     slices.Concat(a.GetStackTable(), b.GetStackTable()),
	}
}

// dictOffsets are the table sizes of the dictionary that another one is
// appended to.
type dictOffsets struct{ mapping, location, function, link, str, attr, stack int32 }

func offsetsOf(d *profilespb.ProfilesDictionary) dictOffsets {
	n := func(l int) int32 { return int32(min(l, 1<<31-1)) } //nolint:gosec // capped above
	return dictOffsets{
		mapping: n(len(d.GetMappingTable())), location: n(len(d.GetLocationTable())),
		function: n(len(d.GetFunctionTable())), link: n(len(d.GetLinkTable())),
		str: n(len(d.GetStringTable())), attr: n(len(d.GetAttributeTable())), stack: n(len(d.GetStackTable())),
	}
}

func shiftAll(idx []int32, by int32) {
	for i := range idx {
		idx[i] += by
	}
}

func (o dictOffsets) shiftValueType(vt *profilespb.ValueType) {
	if vt != nil {
		vt.TypeStrindex += o.str
		vt.UnitStrindex += o.str
	}
}

func (o dictOffsets) shiftProfile(p *profilespb.Profile) {
	o.shiftValueType(p.SampleType)
	o.shiftValueType(p.PeriodType)
	shiftAll(p.AttributeIndices, o.attr)
	for _, s := range p.Samples {
		s.StackIndex += o.stack
		s.LinkIndex += o.link
		shiftAll(s.AttributeIndices, o.attr)
	}
}

func (o dictOffsets) shiftDict(d *profilespb.ProfilesDictionary) {
	for _, m := range d.GetMappingTable() {
		m.FilenameStrindex += o.str
		shiftAll(m.AttributeIndices, o.attr)
	}
	for _, l := range d.GetLocationTable() {
		l.MappingIndex += o.mapping
		shiftAll(l.AttributeIndices, o.attr)
		for _, ln := range l.Lines {
			ln.FunctionIndex += o.function
		}
	}
	for _, f := range d.GetFunctionTable() {
		f.NameStrindex += o.str
		f.SystemNameStrindex += o.str
		f.FilenameStrindex += o.str
	}
	for _, a := range d.GetAttributeTable() {
		a.KeyStrindex += o.str
		a.UnitStrindex += o.str
	}
	for _, s := range d.GetStackTable() {
		shiftAll(s.LocationIndices, o.location)
	}
}
