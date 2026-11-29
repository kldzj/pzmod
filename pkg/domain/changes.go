package domain

import (
	"slices"
	"strings"
)

// Delta summarizes how one ordered list changed.
type Delta struct {
	Added     int
	Removed   int
	Rewritten int // entries kept but written differently (ModsDelta only)
	Reordered bool
}

// Empty reports whether nothing changed.
func (d Delta) Empty() bool {
	return d.Added == 0 && d.Removed == 0 && d.Rewritten == 0 && !d.Reordered
}

// ListDelta compares two ordered lists by set membership and order. Reordered is
// true only when the elements common to both appear in a different relative order.
func ListDelta(old, nw []string) Delta {
	oldSet := make(map[string]struct{}, len(old))
	for _, v := range old {
		oldSet[v] = struct{}{}
	}
	newSet := make(map[string]struct{}, len(nw))
	for _, v := range nw {
		newSet[v] = struct{}{}
	}
	var d Delta
	for _, v := range nw {
		if _, ok := oldSet[v]; !ok {
			d.Added++
		}
	}
	for _, v := range old {
		if _, ok := newSet[v]; !ok {
			d.Removed++
		}
	}
	// Compare relative order of the intersection.
	var oc, nc []string
	for _, v := range old {
		if _, ok := newSet[v]; ok {
			oc = append(oc, v)
		}
	}
	for _, v := range nw {
		if _, ok := oldSet[v]; ok {
			nc = append(nc, v)
		}
	}
	for i := range oc {
		if oc[i] != nc[i] {
			d.Reordered = true
			break
		}
	}
	return d
}

// ModsDelta compares two Mods= lists by logical mod ID, so rewriting an entry's
// form ("100100\X" to "\X", or "X" to "\X") counts as one rewrite rather than
// an addition plus a removal. A mod counts as rewritten when the entries that
// carry its ID differ, including when a duplicate of it is dropped. Order is
// compared on where each mod actually loads: its first entry that is not
// pinned (pinned entries never load), or its first entry if all are pinned.
// So dropping a dead pin that sat ahead of its loadable twin is not a reorder.
func ModsDelta(old, nw []string) Delta {
	group := func(tokens []string) (order []string, forms map[string][]string) {
		forms = map[string][]string{}
		firstAny := map[string]int{}
		firstLoad := map[string]int{}
		for i, t := range tokens {
			r := ParseModRef(t)
			if r.ID == "" {
				continue
			}
			if _, seen := forms[r.ID]; !seen {
				order = append(order, r.ID)
				firstAny[r.ID] = i
			}
			if _, seen := firstLoad[r.ID]; !seen && !r.Pinned() {
				firstLoad[r.ID] = i
			}
			forms[r.ID] = append(forms[r.ID], strings.TrimSpace(t))
		}
		pos := func(id string) int {
			if i, ok := firstLoad[id]; ok {
				return i
			}
			return firstAny[id]
		}
		slices.SortStableFunc(order, func(a, b string) int { return pos(a) - pos(b) })
		return order, forms
	}
	oldOrder, oldForms := group(old)
	newOrder, newForms := group(nw)

	d := ListDelta(oldOrder, newOrder)
	for id, of := range oldForms {
		if nf, ok := newForms[id]; ok && !slices.Equal(of, nf) {
			d.Rewritten++
		}
	}
	return d
}
