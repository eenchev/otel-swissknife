package model

import (
	"reflect"
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
)

func strAttr(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

// The first service attribute that a resource has wins; service.name is the
// last fallback, and an empty value does not count.
func TestServiceOf(t *testing.T) {
	t.Cleanup(func() { SetServiceAttributes(nil) })
	attrs := []*commonpb.KeyValue{strAttr("service.name", "checkout"), strAttr("app.name", ""), strAttr("k8s.deployment.name", "pay")}
	if got := ServiceOf(attrs); got != "checkout" {
		t.Errorf("default: %q", got)
	}
	SetServiceAttributes([]string{" app.name ", "k8s.deployment.name", "", "app.name"})
	if got := ServiceAttributes(); !reflect.DeepEqual(got, []string{"app.name", "k8s.deployment.name"}) {
		t.Errorf("keys %v", got)
	}
	if got := ServiceOf(attrs); got != "pay" {
		t.Errorf("custom: %q", got)
	}
	if got := ServiceOf(attrs[:2]); got != "checkout" {
		t.Errorf("fallback: %q", got)
	}
	if got := ServiceOf(nil); got != "" {
		t.Errorf("none: %q", got)
	}
	SetServiceAttributes(nil)
	if got := ServiceAttributes(); len(got) != 0 {
		t.Errorf("reset: %v", got)
	}
}
