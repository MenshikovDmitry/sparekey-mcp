package spec

import (
	"testing"
)

func TestSelfReferencingSchema(t *testing.T) {
	root := map[string]any{"components": map[string]any{"schemas": map[string]any{
		"Loop": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Loop"}},
	}}}
	if got := bodyFields(root, map[string]any{"$ref": "#/components/schemas/Loop"}); got == "" {
		t.Fatal("empty")
	}
}
