package domain

import "testing"

func TestParseModRef(t *testing.T) {
	cases := []struct{ in, ws, id string }{
		{"tsarslib", "", "tsarslib"},
		{`\tsarslib`, "", "tsarslib"},
		{`2392709985\tsarslib`, "2392709985", "tsarslib"},
		{`  \ Spaced `, "", "Spaced"},
		{"", "", ""},
		{`\`, "", ""},
		{`100\`, "100", ""},
		// The ID is the text after the LAST backslash. pzmod v3.1.x wrote these
		// when a Workshop page itself declared "\X" or "100100\X"; the game
		// strips every backslash, so all of them are pins on Build 42.20+.
		{`\\tsarslib`, "", "tsarslib"},
		{`\2392709985\tsarslib`, "2392709985", "tsarslib"},
		{`2392709985\2392709985\tsarslib`, "2392709985", "tsarslib"},
		{` 2392709985 \ \ tsarslib `, "2392709985", "tsarslib"},
	}
	for _, c := range cases {
		r := ParseModRef(c.in)
		if r.Workshop != c.ws || r.ID != c.id {
			t.Errorf("ParseModRef(%q) = {ws:%q id:%q}; want {ws:%q id:%q}", c.in, r.Workshop, r.ID, c.ws, c.id)
		}
		if r.Raw != c.in {
			t.Errorf("ParseModRef(%q).Raw = %q; want %q", c.in, r.Raw, c.in)
		}
	}
}

func TestModToken(t *testing.T) {
	cases := []struct {
		id   string
		expl bool
		want string
	}{
		{"tsarslib", true, `\tsarslib`},
		{"tsarslib", false, "tsarslib"},
		{"", true, ""},
		{"", false, ""},
		// Any token form is accepted and reduced to its logical ID first, so a
		// raw value scraped from a Workshop page can never produce a pin.
		{`\tsarslib`, true, `\tsarslib`},
		{`\\tsarslib`, true, `\tsarslib`},
		{`2392709985\tsarslib`, true, `\tsarslib`},
		{`\2392709985\tsarslib`, true, `\tsarslib`},
		{`2392709985\tsarslib`, false, "tsarslib"},
		{` tsarslib `, false, "tsarslib"},
		{`2392709985\`, true, ""},
	}
	for _, c := range cases {
		if got := ModToken(c.id, c.expl); got != c.want {
			t.Errorf("ModToken(%q,%v) = %q; want %q", c.id, c.expl, got, c.want)
		}
		// Idempotent: rendering a rendered token changes nothing.
		once := ModToken(c.id, c.expl)
		if twice := ModToken(once, c.expl); twice != once {
			t.Errorf("ModToken not idempotent for %q,%v: %q then %q", c.id, c.expl, once, twice)
		}
	}
}

func TestModRefPinned(t *testing.T) {
	for in, want := range map[string]bool{
		"X":         false,
		`\X`:        false,
		`\\X`:       false,
		`100\X`:     true,
		`\100\X`:    true,
		`100\100\X`: true,
		`100\`:      false, // no mod ID: garbage, not a pin
		"":          false,
	} {
		if got := ParseModRef(in).Pinned(); got != want {
			t.Errorf("ParseModRef(%q).Pinned() = %v; want %v", in, got, want)
		}
	}
}

// TestFormatModRef locks that the workshop argument is never written: Build
// 42.20 strips every backslash from Mods= before matching, so a pinned
// "2392709985\tsarslib" would be read as "2392709985tsarslib" and never load.
func TestFormatModRef(t *testing.T) {
	cases := []struct {
		ws, id string
		expl   bool
		want   string
	}{
		{"2392709985", "tsarslib", true, `\tsarslib`},
		{"", "tsarslib", true, `\tsarslib`},
		{"2392709985", "tsarslib", false, "tsarslib"},
		{"", "", true, ""},
	}
	for _, c := range cases {
		if got := FormatModRef(c.ws, c.id, c.expl); got != c.want {
			t.Errorf("FormatModRef(%q,%q,%v) = %q; want %q", c.ws, c.id, c.expl, got, c.want)
		}
	}
}

func TestDedupeMods(t *testing.T) {
	got := DedupeMods([]string{`\X`, "X", `W1\X`, `W2\X`, `\Y`, "", `\`})
	want := []string{`\X`, `W1\X`, `W2\X`, `\Y`}
	if len(got) != len(want) {
		t.Fatalf("DedupeMods = %v; want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("DedupeMods = %v; want %v", got, want)
		}
	}
}
