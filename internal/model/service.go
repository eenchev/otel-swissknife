package model

import (
	"strings"
	"sync/atomic"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
)

// ServiceNameKey is the resource attribute of the service in the semantic
// conventions. It is always the last fallback of the service attributes.
const ServiceNameKey = "service.name"

// serviceKeys are the resource attributes that name the service, in order.
var serviceKeys atomic.Pointer[[]string]

// CleanServiceAttributes trims the keys and drops empty and repeated keys.
func CleanServiceAttributes(keys []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// SetServiceAttributes sets the resource attributes that name the service
// of an item, in order. The first one that a resource has wins;
// service.name is always the last fallback. Empty keys means service.name
// only.
func SetServiceAttributes(keys []string) {
	k := CleanServiceAttributes(keys)
	serviceKeys.Store(&k)
}

// ServiceAttributes returns the keys of SetServiceAttributes, without the
// service.name fallback when it was not named.
func ServiceAttributes() []string {
	if p := serviceKeys.Load(); p != nil {
		return append([]string{}, (*p)...)
	}
	return []string{}
}

// ServiceOf returns the service of a resource: the value of the first
// service attribute that it has, else service.name, else "".
func ServiceOf(attrs []*commonpb.KeyValue) string {
	if p := serviceKeys.Load(); p != nil {
		for _, k := range *p {
			if val, ok := LookupAttr(attrs, k); ok {
				if s := AnyToString(val); s != "" {
					return s
				}
			}
		}
	}
	if val, ok := LookupAttr(attrs, ServiceNameKey); ok {
		return AnyToString(val)
	}
	return ""
}
