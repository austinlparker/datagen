package model

import "go.opentelemetry.io/otel/attribute"

// Attr returns the value for key if present on the span.
func (s *Span) Attr(key string) (attribute.Value, bool) {
	for _, kv := range s.Attrs {
		if string(kv.Key) == key {
			return kv.Value, true
		}
	}
	return attribute.Value{}, false
}

// HasAttr reports whether the span carries key.
func (s *Span) HasAttr(key string) bool {
	_, ok := s.Attr(key)
	return ok
}

// Pick returns the subset of the span's attributes whose keys are in keys,
// preserving the span's order. Used to project a bounded attribute set onto a
// derived metric.
func (s *Span) Pick(keys ...string) []attribute.KeyValue {
	out := make([]attribute.KeyValue, 0, len(keys))
	for _, kv := range s.Attrs {
		for _, k := range keys {
			if string(kv.Key) == k {
				out = append(out, kv)
				break
			}
		}
	}
	return out
}

// StrAttr returns a string attribute value or fallback.
func (s *Span) StrAttr(key, fallback string) string {
	if v, ok := s.Attr(key); ok {
		return v.AsString()
	}
	return fallback
}

// IntAttr returns an int64 attribute value if present and integer-typed.
func (s *Span) IntAttr(key string) (int64, bool) {
	if v, ok := s.Attr(key); ok && v.Type() == attribute.INT64 {
		return v.AsInt64(), true
	}
	return 0, false
}
