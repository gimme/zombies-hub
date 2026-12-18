package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"zombies/internal/launcherapi"
	"zombies/internal/plutonium"
)

// t5Copy makes a player's own copy of Black Ops, with the zones of its maps, and returns its folder.
func t5Copy(t *testing.T, maps ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Call of Duty Black Ops")
	write(t, filepath.Join(dir, "zone", "Common", "common_zombie.ff"), "what the maps share")
	write(t, filepath.Join(dir, "binkw32.dll"), "bink")
	for _, name := range maps {
		write(t, filepath.Join(dir, "zone", "Common", name+".ff"), name)
	}
	return dir
}

// In a room that plays Black Ops on Plutonium, the launcher starts that game from the player's own copy of it, with
// Plutonium's program for it, into the room's game: it says which of the server's maps the copy has, and notes the
// copy's folder for Plutonium's own launcher. The game stays open, and joins the room's next game from its console, as
// Black Ops II does, and it leaves a room's game that ends.
func TestBlackOpsOnPlutonium(t *testing.T) {
	l := newFakeServer(t)
	const theater, moon = "zone/Common/zombie_theater.ff", "zone/Common/zombie_moon.ff"
	gameOf := func(id string, up bool) *launcherapi.Game {
		return &launcherapi.Game{ID: id, Port: l.port(), Password: "pw", Name: "Ann", Up: up}
	}
	l.play = launcherapi.Play{Player: "Ann", Room: "ABCD", Of: launcherapi.T5, Needs: theater, Game: gameOf("first", true),
		Titles: map[string]launcherapi.Title{
			launcherapi.T5: {Zones: []string{moon, theater}, Plutonium: 1},
			launcherapi.T6: {Zones: []string{"zone/all/zm_transit.ff"}, Plutonium: 1},
		}}
	own := t5Copy(t, "zombie_theater")
	tl := newTestLauncher(t, "")
	tl.joinEvery = time.Second
	tl.screen = func() (int, int, int) { return 1920, 1080, 60 }
	tl.copies = func(of *title) []string { return map[*title][]string{titleT5: {own}}[of] }
	var mu sync.Mutex
	var games []*fakeGame
	var settings []byte // the game's config on Plutonium, as the game finds it when it starts
	tl.start = func(exe, line, dir string) (game, error) {
		g := &fakeGame{}
		g.open.Store(true)
		mu.Lock()
		defer mu.Unlock()
		settings, _ = os.ReadFile(filepath.Join(tl.plutonium, filepath.FromSlash(t5Config)))
		tl.started, games = append(tl.started, started{exe, line, dir}), append(games, g)
		return g, nil
	}
	// what the launcher typed into the console of the one game that it started
	typed := func() []string {
		mu.Lock()
		defer mu.Unlock()
		if len(games) != 1 {
			return nil
		}
		return games[0].typed()
	}
	set := func(change func(play *launcherapi.Play)) {
		l.mu.Lock()
		defer l.mu.Unlock()
		change(&l.play)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- tl.run(ctx, []string{l.link()}) }()
	join := fmt.Sprintf("password pw;connect 127.0.0.1:%d", l.port())
	began := time.Now()
	eventually(t, "Black Ops started, and was told to join as the room's game has nothing of it", func() bool {
		return slices.Equal(typed(), []string{join})
	})
	if took := time.Since(began); took < tl.joinEvery/3 {
		t.Errorf("it was told to join after %s, before its command line could", took)
	}
	exe := filepath.Join(tl.plutonium, filepath.FromSlash(plutonium.Bootstrapper))
	want := fmt.Sprintf(`"%s" t5sp "%s" -lan +name "Ann" +set password pw +connect 127.0.0.1:%d`, exe, own, l.port())
	mu.Lock()
	if got := tl.started[0]; got.line != want || got.dir != tl.plutonium {
		t.Errorf("started: %+v, not %s", got, want)
	}
	// the PC's first game of Black Ops on Plutonium found the launcher's settings, for the PC's screen
	if !strings.Contains(string(settings), "seta r_mode \"1920x1080\"\n") {
		t.Errorf("the game started with the config %q", settings)
	}
	mu.Unlock()
	for _, name := range []string{"games/t5sp.exe", "games/t6zm.exe"} {
		if !isFile(filepath.Join(tl.plutonium, filepath.FromSlash(name))) {
			t.Errorf("the PC's copy of Plutonium has no %s", name)
		}
	}
	l.mu.Lock()
	of, has := l.ofs[len(l.ofs)-1], l.has[len(l.has)-1]
	l.mu.Unlock()
	if of != launcherapi.T5 || has != theater {
		t.Errorf("the launcher said that it is at %q, whose folder has %q", of, has)
	}
	config := read(t, filepath.Join(tl.plutonium, plutoniumConfig))
	if said, _ := json.Marshal(map[string]string{"t5Path": own}); config != string(said) {
		t.Errorf("Plutonium's settings: %s, and not %s", config, said)
	}
	// the room's game ends with the player's game in it, and the room's next game comes
	set(func(play *launcherapi.Play) { play.InGame, play.Game = true, nil })
	set(func(play *launcherapi.Play) { play.Leave = true })
	eventually(t, "Black Ops left the room's game that ends", func() bool {
		return slices.Equal(typed(), []string{join, leaveLine})
	})
	set(func(play *launcherapi.Play) {
		play.InGame, play.Leave, play.Game = false, false, gameOf("second", true)
	})
	eventually(t, "the same game joined the room's next one", func() bool {
		return slices.Equal(typed(), []string{join, leaveLine, join})
	})
	cancel()
	<-done
}

// On a PC without Black Ops, where the server sends its game files, the launcher downloads them at the room's Download
// button alone, into a folder of their own, and the game starts from there.
func TestBlackOpsDownloads(t *testing.T) {
	const theater = "zone/Common/zombie_theater.ff"
	l := newFakeServer(t)
	l.t5 = map[string]string{"binkw32.dll": "bink", "zone/Common/common_zombie.ff": "what the maps share",
		theater: "Kino", "main/iw_00.iwd": "an archive"}
	l.play = launcherapi.Play{Player: "Ann", Room: "ABCD", Of: launcherapi.T5, Needs: theater,
		Game: &launcherapi.Game{ID: "one", Port: l.port(), Password: "pw", Name: "Ann"},
		Titles: map[string]launcherapi.Title{
			launcherapi.T5: {Zones: []string{theater}, Plutonium: 1, Downloads: true}}}
	tl := newTestLauncher(t, "")
	dir := filepath.Join(tl.home, "t5")
	tl.run(context.Background(), []string{l.link()})
	if len(tl.started) != 0 || isFile(filepath.Join(dir, "binkw32.dll")) {
		t.Errorf("a run that no Download started: started %+v, or downloaded the game", tl.started)
	}
	tl.again("")
	if code := tl.run(context.Background(), []string{l.download()}); code != 0 || len(tl.started) != 1 ||
		!strings.Contains(tl.started[0].line, `t5sp "`+dir+`" -lan`) {
		t.Fatalf("Download: %d, started %+v\n%s", code, tl.started, tl.out)
	}
	for path, text := range l.t5 {
		if got := read(t, filepath.Join(dir, filepath.FromSlash(path))); got != text {
			t.Errorf("%s: %q, not %q", path, got, text)
		}
	}
	// a program that is none of the game's own is not taken, though it comes from the same server
	l.t5["BlackOps.exe"] = "anything"
	tl.again("")
	if code := tl.run(context.Background(), []string{l.link()}); code == 0 || len(tl.started) != 0 ||
		isFile(filepath.Join(dir, "BlackOps.exe")) {
		t.Errorf("a server with another program: %d, started %+v", code, tl.started)
	}
}

// The launcher's list of Black Ops' own programs is what the server sends of them (server/gamefiles.go: t5Sends): the
// library that Plutonium's program loads, and DirectX's installers, each of which Black Ops II comes with too.
func TestBlackOpsPrograms(t *testing.T) {
	programs := ownPrograms()
	own, two := programs[titleT5.id], map[string]bool{}
	for _, hash := range programs[titleT6.id] {
		two[hash] = true
	}
	if own["binkw32.dll"] == "" || own["redist/directx/dxsetup.exe"] == "" {
		t.Errorf("the list lacks what the game needs: %d programs", len(own))
	}
	for path, hash := range own {
		if path != "binkw32.dll" && (!strings.HasPrefix(path, "redist/directx/") || !two[hash]) {
			t.Errorf("%s (%s) is none of DirectX's installers as Black Ops II has them", path, hash)
		}
	}
}

// A PC without Black Ops starts nothing for a room that plays it on Plutonium, and downloads nothing where the server
// sends none of that game's files. The server hears that the PC has no copy of the game.
func TestBlackOpsNeedsTheGame(t *testing.T) {
	l := newFakeServer(t)
	l.play = launcherapi.Play{Player: "Ann", Room: "ABCD", Of: launcherapi.T5, Needs: "zone/Common/zombie_theater.ff",
		Titles: map[string]launcherapi.Title{launcherapi.T5: {Zones: []string{"zone/Common/zombie_theater.ff"}, Plutonium: 1}}}
	tl := newTestLauncher(t, "")
	tl.copies = func(*title) []string { return nil }
	tl.run(context.Background(), []string{l.link()})
	if len(tl.started) != 0 || len(l.calls()) != 0 {
		t.Errorf("started %+v", tl.started)
	}
	if say := "Couldn't find Black Ops on this PC. Install it with Steam"; !strings.Contains(tl.out.String(), say) {
		t.Errorf("the launcher didn't say %q:\n%s", say, tl.out)
	}
}

// Each title that the launcher starts keeps its folders apart from the others' in the config.
func TestTitlesFolders(t *testing.T) {
	var c config
	for _, of := range titles {
		*c.own(of), *c.files(of) = of.id+" own", of.id+" files"
	}
	for _, of := range titles {
		if *c.own(of) != of.id+" own" || *c.files(of) != of.id+" files" {
			t.Errorf("%s: its copy %q, its downloads %q", of.name, *c.own(of), *c.files(of))
		}
	}
	if c.T5 != "t5 own" || c.T6 != "t6 own" || c.T7Files != "t7 files" {
		t.Errorf("the config: %+v", c)
	}
}
