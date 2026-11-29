package domain

import "testing"

func TestListDelta(t *testing.T) {
	cases := []struct {
		name     string
		old, new []string
		want     Delta
	}{
		{"identical", []string{"a", "b"}, []string{"a", "b"}, Delta{}},
		{"added", []string{"a"}, []string{"a", "b"}, Delta{Added: 1}},
		{"removed", []string{"a", "b"}, []string{"a"}, Delta{Removed: 1}},
		{"reordered", []string{"a", "b"}, []string{"b", "a"}, Delta{Reordered: true}},
		{"add+remove+reorder", []string{"a", "b", "c"}, []string{"c", "a", "d"}, Delta{Added: 1, Removed: 1, Reordered: true}},
		{"empty both", nil, nil, Delta{}},
		{"added from nil", nil, []string{"a"}, Delta{Added: 1}},
		{"removed to nil", []string{"a"}, nil, Delta{Removed: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ListDelta(tc.old, tc.new)
			if got != tc.want {
				t.Fatalf("ListDelta(%v,%v)=%+v want %+v", tc.old, tc.new, got, tc.want)
			}
		})
	}
}

// TestModsDelta locks that Mods= changes are counted per logical mod ID, so
// rewriting an entry's form (unpinning "100\X" to "\X") reads as one rewrite
// instead of one addition plus one removal.
func TestModsDelta(t *testing.T) {
	cases := []struct {
		name     string
		old, new []string
		want     Delta
	}{
		{"identical", []string{"A", `\B`}, []string{"A", `\B`}, Delta{}},
		{"unpinned", []string{"A", `100\X`, `200\Y`}, []string{"A", `\X`, `\Y`}, Delta{Rewritten: 2}},
		{"form only", []string{"X"}, []string{`\X`}, Delta{Rewritten: 1}},
		{"added", []string{"A"}, []string{"A", `\B`}, Delta{Added: 1}},
		{"removed", []string{"A", `\B`}, []string{"A"}, Delta{Removed: 1}},
		{"reordered", []string{`\A`, `\B`}, []string{`\B`, `\A`}, Delta{Reordered: true}},
		// X loads from "\X" (after A) both before and after, so nothing moved.
		{"pin dropped for loadable twin", []string{`100\X`, "A", `\X`}, []string{"A", `\X`}, Delta{Rewritten: 1}},
		{"all-pinned mod keeps its slot", []string{`100\X`, "A"}, []string{`\X`, "A"}, Delta{Rewritten: 1}},
		{"mixed", []string{`1\A`, "B", "C"}, []string{"C", `\A`, `\D`}, Delta{Added: 1, Removed: 1, Rewritten: 1, Reordered: true}},
		{"empty both", nil, nil, Delta{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ModsDelta(tc.old, tc.new)
			if got != tc.want {
				t.Fatalf("ModsDelta(%v,%v)=%+v want %+v", tc.old, tc.new, got, tc.want)
			}
			if got.Empty() != (tc.want == Delta{}) {
				t.Fatalf("Empty()=%v for %+v", got.Empty(), got)
			}
		})
	}
}
