package capture

import (
	"encoding/hex"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
)

type attrKV = commonpb.KeyValue

func attrValue(kv *attrKV) any {
	switch x := kv.GetValue().GetValue().(type) {
	case *commonpb.AnyValue_IntValue:
		return x.IntValue
	case *commonpb.AnyValue_DoubleValue:
		return model.Float(x.DoubleValue)
	case *commonpb.AnyValue_BoolValue:
		return x.BoolValue
	}
	return model.AnyToString(kv.GetValue())
}

func hexID(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return hex.EncodeToString(b)
}
