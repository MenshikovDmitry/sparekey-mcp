package mcpsrv

import (
	"fmt"
	"testing"
)

func TestKeyList(t *testing.T) {
	if got := keyList(obj{{"id", 1}, {"name", "x"}}); got != "{id, name}" {
		t.Fatalf("small: %q", got)
	}
	big := obj{}
	for i := 0; i < 15; i++ {
		big = append(big, kv{fmt.Sprintf("k%d", i), i})
	}
	if got := keyList(big); got != "{k0, k1, k2, k3, k4, k5, k6, k7, k8, k9, k10, k11, ...3 more keys}" {
		t.Fatalf("big: %q", got)
	}
}
