package pii

import (
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Scrub replaces each value in s that a detector finds with Mask. It
// returns the new string and the number of masked values.
func Scrub(s string) (out string, masked int) {
	for _, d := range detectors {
		if !d.pre(s) {
			continue
		}
		s = d.re.ReplaceAllStringFunc(s, func(m string) string {
			if d.valid != nil && !d.valid(m) {
				return m
			}
			masked++
			return Mask
		})
	}
	return s, masked
}

// IsSecretKey reports whether an attribute or header key names a secret,
// for example db.password or authorization.
func IsSecretKey(k string) bool { return secretKey(k) }

// maskValue returns the masked form of a value with a secret key, and
// false when the value is empty or masked already.
func maskValue(s string) (string, bool) {
	if redacted(s) {
		return s, false
	}
	return Mask, true
}

// ScrubMessage masks values in an OTLP message, in place. The value of an
// attribute whose key names a secret, or is in keys, becomes Mask. In all
// other strings (values, names, messages), Scrub masks what the detectors
// find. It returns the number of masked values.
func ScrubMessage(m proto.Message, keys map[string]bool) int {
	n := 0
	scrubMsg(m.ProtoReflect(), keys, &n)
	return n
}

func scrubMsg(m protoreflect.Message, keys map[string]bool, n *int) {
	if scrubLeaf(m, keys, n) {
		return
	}
	var texts []protoreflect.FieldDescriptor
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.Kind() == protoreflect.StringKind:
			texts = append(texts, fd)
		case fd.Message() == nil:
		case fd.IsList():
			l := v.List()
			for i := range l.Len() {
				scrubMsg(l.Get(i).Message(), keys, n)
			}
		case fd.IsMap():
			if fd.MapValue().Message() != nil {
				v.Map().Range(func(_ protoreflect.MapKey, mv protoreflect.Value) bool {
					scrubMsg(mv.Message(), keys, n)
					return true
				})
			}
		default:
			scrubMsg(v.Message(), keys, n)
		}
		return true
	})
	for _, fd := range texts {
		scrubText(m, fd, n)
	}
}

// scrubLeaf masks an attribute with a secret key or a string value, and
// reports whether m is done.
func scrubLeaf(m protoreflect.Message, keys map[string]bool, n *int) bool {
	switch x := m.Interface().(type) {
	case *commonpb.KeyValue:
		if secretKey(x.GetKey()) || keys[x.GetKey()] {
			if _, ok := maskValue(x.GetValue().GetStringValue()); ok || !isString(x.GetValue()) {
				x.Value = &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: Mask}}
				*n++
			}
			return true
		}
	case *commonpb.AnyValue:
		if sv, ok := x.GetValue().(*commonpb.AnyValue_StringValue); ok {
			var c int
			sv.StringValue, c = Scrub(sv.StringValue)
			*n += c
			return true
		}
	}
	return false
}

// scrubText scrubs a string field, or a list of strings, such as a span
// name or the string table of profiles. Attribute keys stay.
func scrubText(m protoreflect.Message, fd protoreflect.FieldDescriptor, n *int) {
	if fd.Name() == "key" {
		return
	}
	if fd.IsList() {
		l := m.Mutable(fd).List()
		for i := range l.Len() {
			s, c := Scrub(l.Get(i).String())
			l.Set(i, protoreflect.ValueOfString(s))
			*n += c
		}
		return
	}
	s, c := Scrub(m.Get(fd).String())
	if c > 0 {
		m.Set(fd, protoreflect.ValueOfString(s))
		*n += c
	}
}

// isString reports whether v is a string value (or empty).
func isString(v *commonpb.AnyValue) bool {
	if v.GetValue() == nil {
		return true
	}
	_, ok := v.GetValue().(*commonpb.AnyValue_StringValue)
	return ok
}

// ScrubJSON masks values in a decoded JSON tree (maps, lists and
// strings), as ScrubMessage does: the string value of a key that names a
// secret, or is in keys, becomes Mask. It returns the new tree and the
// number of masked values.
func ScrubJSON(v any, keys map[string]bool) (out any, masked int) {
	out = scrubJSON("", v, keys, &masked)
	return out, masked
}

func scrubJSON(key string, v any, keys map[string]bool, n *int) any {
	switch x := v.(type) {
	case string:
		if secretKey(key) || keys[key] {
			s, ok := maskValue(x)
			if ok {
				*n++
			}
			return s
		}
		s, c := Scrub(x)
		*n += c
		return s
	case map[string]any:
		for k, e := range x {
			x[k] = scrubJSON(k, e, keys, n)
		}
	case []any:
		for i, e := range x {
			x[i] = scrubJSON(key, e, keys, n)
		}
	}
	return v
}
