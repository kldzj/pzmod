package build

import "testing"

func TestExplicitTokens(t *testing.T) {
	for b, want := range map[Build]bool{B42: true, B41: false, Unknown: false} {
		if got := b.ExplicitTokens(); got != want {
			t.Errorf("%q.ExplicitTokens() = %v; want %v", b, got, want)
		}
	}
}
