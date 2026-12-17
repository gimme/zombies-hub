package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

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
	tl.copies = func(of *title) []string { return map[*title][]string{titleT5: {own}}[of] }
	var mu sync.Mutex
	var games []*fakeGame
	tl.start = func(exe, line, dir string) (game, error) {
		g := &fakeGame{}
		g.open.Store(true)
		mu.Lock()
		defer mu.Unlock()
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
	eventually(t, "Black Ops started, and was told to join as the room's game is up", func() bool {
		return slices.Equal(typed(), []string{join})
	})
	exe := filepath.Join(tl.plutonium, filepath.FromSlash(plutonium.Bootstrapper))
	want := fmt.Sprintf(`"%s" t5sp "%s" -lan +name "Ann" +set password pw +connect 127.0.0.1:%d`, exe, own, l.port())
	mu.Lock()
	if got := tl.started[0]; got.line != want || got.dir != tl.plutonium {
		t.Errorf("started: %+v, not %s", got, want)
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

// A PC without Black Ops starts nothing for a room that plays it on Plutonium, and downloads nothing: the server sends
// a launcher none of that game's files. The server hears that the PC has no copy of the game.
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
