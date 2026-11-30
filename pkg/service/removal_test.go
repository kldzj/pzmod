package service

import (
	"reflect"
	"testing"

	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/steam"
)

// TestRemovalDeclMoodleFrameworkPair locks the real Moodle Framework pair on
// Build 42: removing the Build 42 item removes MoodleFramework, although the
// Build 41 item still names it (its page and root mod.info), because that
// item loads MoodleFrameworkOBSOLETE on this build, not MoodleFramework.
func TestRemovalDeclMoodleFrameworkPair(t *testing.T) {
	items := map[string]steam.WorkshopItem{
		"2859296947": {PublishedFileID: "2859296947", Description: "Mod ID: MoodleFramework\n", LocalMods: []steam.LocalMod{
			{ID: "MoodleFrameworkOBSOLETE", B41ID: "MoodleFramework", B42ID: "MoodleFrameworkOBSOLETE", Declared: []string{"MoodleFramework", "MoodleFrameworkOBSOLETE"}}}},
		"3396446795": {PublishedFileID: "3396446795", Description: "Mod ID: MoodleFramework\n", LocalMods: []steam.LocalMod{
			{ID: "MoodleFramework", B42ID: "MoodleFramework", Declared: []string{"MoodleFramework"}}}},
	}
	sm := domain.ServerMods{Mods: []string{`\MoodleFramework`}, WorkshopItems: []string{"2859296947", "3396446795"}}
	if plan := domain.PlanRemoval("3396446795", RemovalDecl(items, "3396446795"), sm); !reflect.DeepEqual(plan.Mods, []string{"MoodleFramework"}) {
		t.Errorf("removing the Build 42 item: plan.Mods = %v; want [MoodleFramework]", plan.Mods)
	}
	// A legacy item whose download has only a Build 41 mod.info loads
	// nothing on Build 42, so its page's ID doesn't keep the mod either.
	items["100"] = steam.WorkshopItem{PublishedFileID: "100", Description: "Mod ID: MoodleFramework\n", LocalFound: true,
		LocalMods: []steam.LocalMod{{B41ID: "MoodleFramework", Declared: []string{"MoodleFramework"}}}}
	sm.WorkshopItems = append(sm.WorkshopItems, "100")
	if plan := domain.PlanRemoval("3396446795", RemovalDecl(items, "3396446795"), sm); !reflect.DeepEqual(plan.Mods, []string{"MoodleFramework"}) {
		t.Errorf("with a Build 41-only download installed: plan.Mods = %v; want [MoodleFramework]", plan.Mods)
	}
	delete(items, "100")
	// Removing the Build 41 item keeps it: the Build 42 item loads it.
	if plan := domain.PlanRemoval("2859296947", RemovalDecl(items, "2859296947"), sm); len(plan.Mods) != 0 {
		t.Errorf("removing the Build 41 item: plan.Mods = %v; want none (the other item loads it)", plan.Mods)
	}
}
