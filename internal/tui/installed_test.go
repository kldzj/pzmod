package tui

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"
	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/steam"
	"github.com/kldzj/pzmod/pkg/steam/steamtest"
	"github.com/kldzj/pzmod/pkg/store"
)

func TestInstalledScrollsToEnd(t *testing.T) {
	const n = 30
	items := make([]steam.WorkshopItem, n)
	ids := make([]string, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("%d", i+1)
		ids[i] = id
		items[i] = steam.WorkshopItem{
			Result:          1,
			FileType:        steam.FileTypeMod,
			PublishedFileID: id,
			Title:           fmt.Sprintf("Mod-%02d-Title", i+1),
			Description:     fmt.Sprintf("Mod ID: Mod%02d\n", i+1),
		}
	}
	fake := steamtest.New(items...)
	iniContent := "WorkshopItems=" + strings.Join(ids, ";") + "\nMods=\n"

	tm, _ := openProfileModelWith(t, fake, iniContent)
	tm.Send(PushMsg{Screen: NewInstalled()})

	// Wait for items to load AND verify the hint is not clipped in the initial full-frame
	// render. Bubbletea's partial renderer does not re-emit unchanged lines in subsequent
	// frames, so "esc: back" (hint, line 26) would be absent from the End-key diff if its
	// position is unchanged. We assert both in this first full frame where both must appear.
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("Mod-01-Title")) && bytes.Contains(b, []byte("esc: back"))
	}, teatest.WithDuration(3*time.Second), teatest.WithCheckInterval(20*time.Millisecond))

	// Jump to the last item - without windowing the bottom items are clipped.
	tm.Send(tea.KeyMsg{Type: tea.KeyEnd})
	waitForText(t, tm, "Mod-30-Title")
}

// TestInstalledAOpensAddByID verifies that pressing 'a' on the Installed screen
// opens the Add-by-ID input screen, even when the list is empty.
func TestInstalledAOpensAddByID(t *testing.T) {
	fake := steamtest.New()
	tm, _ := openProfileModelWith(t, fake, "WorkshopItems=\nMods=\nMap=\n")
	tm.Send(PushMsg{Screen: NewInstalled()})
	waitForText(t, tm, "nothing installed") // empty state renders

	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	waitForText(t, tm, "Workshop ID") // AddByID placeholder text
}

func TestInstalledListsAndRemoves(t *testing.T) {
	fake := steamtest.New()
	fake.Items["100"] = steam.WorkshopItem{PublishedFileID: "100", Title: "Basements", Description: "Mod ID: Basements\nMap Folder: BaseTiles"}

	tm, m := openProfileModelWith(t, fake, "WorkshopItems=100\nMods=Basements\nMap=BaseTiles\n")
	tm.Send(PushMsg{Screen: NewInstalled()})
	waitForText(t, tm, "Basements")

	// Remove -> confirm -> y
	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	waitForText(t, tm, "Remove")
	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	waitForText(t, tm, "removed")

	sm := m.s.Cfg.ServerMods()
	if sm.HasItem("100") || sm.HasMod("Basements") || sm.HasMap("BaseTiles") {
		t.Fatalf("expected item+owned mod+map removed: %+v", sm)
	}
}

// TestInstalledRemovesEveryFormOfTheItem locks that removing an item also
// removes an entry written as its page's ID when mod.info names another.
func TestInstalledRemovesEveryFormOfTheItem(t *testing.T) {
	content := t.TempDir()
	dir := filepath.Join(content, "100", "mods", "Wallpapers")
	_ = os.MkdirAll(filepath.Join(dir, "42"), 0755)
	_ = os.WriteFile(filepath.Join(dir, "mod.info"), []byte("id=Wallpapers\n"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "42", "mod.info"), []byte("id=WallpapersB42\n"), 0644)
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
		Title: "Wallpapers", Description: "Mod ID: Wallpapers\n"})
	tm, m := openAdHoc(t, fake, "Mods=\\Wallpapers;\\Other\nWorkshopItems=100\nMap=\n",
		store.Profile{Name: "server.ini", Build: "b42", WorkshopContentPath: content}, NewInstalled(), 100, 30)
	waitForText(t, tm, "Wallpapers")
	tm.Send(keyRune('x'))
	waitForText(t, tm, "Remove")
	tm.Send(keyRune('y'))
	waitForText(t, tm, "removed")
	if got := m.s.Cfg.ServerMods().Mods; !reflect.DeepEqual(got, []string{`\Other`}) {
		t.Errorf("Mods = %v; want only \\Other left", got)
	}
}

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
	if plan := domain.PlanRemoval("3396446795", removalDecl(items, "3396446795"), sm); !reflect.DeepEqual(plan.Mods, []string{"MoodleFramework"}) {
		t.Errorf("removing the Build 42 item: plan.Mods = %v; want [MoodleFramework]", plan.Mods)
	}
	// A legacy item whose download has only a Build 41 mod.info loads
	// nothing on Build 42, so its page's ID doesn't keep the mod either.
	items["100"] = steam.WorkshopItem{PublishedFileID: "100", Description: "Mod ID: MoodleFramework\n", LocalFound: true,
		LocalMods: []steam.LocalMod{{B41ID: "MoodleFramework", Declared: []string{"MoodleFramework"}}}}
	sm.WorkshopItems = append(sm.WorkshopItems, "100")
	if plan := domain.PlanRemoval("3396446795", removalDecl(items, "3396446795"), sm); !reflect.DeepEqual(plan.Mods, []string{"MoodleFramework"}) {
		t.Errorf("with a Build 41-only download installed: plan.Mods = %v; want [MoodleFramework]", plan.Mods)
	}
	delete(items, "100")
	// Removing the Build 41 item keeps it: the Build 42 item loads it.
	if plan := domain.PlanRemoval("2859296947", removalDecl(items, "2859296947"), sm); len(plan.Mods) != 0 {
		t.Errorf("removing the Build 41 item: plan.Mods = %v; want none (the other item loads it)", plan.Mods)
	}
}
