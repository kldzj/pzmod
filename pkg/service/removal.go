package service

import (
	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/steam"
)

// RemovalDecl is what domain.PlanRemoval needs to remove the installed item
// target, from the fetched details of the installed items (by Workshop ID):
// every form target may be enabled as (KnownModIDs), and for the other items
// only what they load on this build, so a mod one of them merely knows of from
// another build's files is not kept for it.
func RemovalDecl(items map[string]steam.WorkshopItem, target string) map[string]domain.ModDecl {
	decl := make(map[string]domain.ModDecl, len(items))
	for id, it := range items {
		p := it.Parse()
		mods := p.Mods
		switch {
		case id == target:
			mods = it.KnownModIDs()
		case it.OnlyOtherBuild():
			mods = nil // it loads nothing here, whatever its page says
		}
		decl[id] = domain.ModDecl{Mods: mods, Maps: p.Maps}
	}
	return decl
}
