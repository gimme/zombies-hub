package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"zombies/internal/launcherapi"
	"zombies/internal/plutonium"
)

// Before a PC's first game of Black Ops on Plutonium, the launcher writes the game's config there: a window without
// borders over the main screen, in the screen's own mode, and the best of the game's settings, with no volume among
// them, and the key to aim held. The game then takes neither the config of the player's own copy nor the settings
// that it picks itself. A config that is there stays as it is. A Mac gets none, whose script writes its own, nor does
// a PC whose screen Windows says nothing of.
func TestBlackOpsFirstConfig(t *testing.T) {
	tl := newTestLauncher(t, "")
	file := filepath.Join(tl.plutonium, "storage", "t5", "players", "config.cfg")
	wide := func() (int, int, int) { return 3440, 1440, 144 }
	tl.screen = wide
	for what, change := range map[string]func(){
		"a Mac":                      func() { tl.mac = "5" },
		"a screen of no known size":  func() { tl.screen = func() (int, int, int) { return 0, 0, 60 } },
		"a launcher with no screens": func() { tl.screen = nil },
	} {
		change()
		if first := tl.firstSettings(titleT5); first != "" || !missing(file) || tl.out.Len() != 0 {
			t.Fatalf("%s: a first config was written, or the launcher said so: %q\n%s", what, first, tl.out)
		}
		tl.mac, tl.screen = "", wide
	}
	if first := tl.firstSettings(titleT5); first != "" {
		t.Errorf("Black Ops' command line got %q", first)
	}
	config := read(t, file)
	for _, line := range []string{`seta r_fullscreen "0"`, `seta r_noborder "1"`, `seta r_mode "3440x1440"`,
		`seta r_displayRefresh "144 Hz"`, `seta vid_xpos "0"`, `seta vid_ypos "0"`, `seta com_recommendedSet "1"`,
		`seta r_vsync "0"`, `seta com_maxfps "200"`, `seta r_aaSamples "4"`, `seta sm_enable "1"`,
		`seta ai_corpseCount "16"`, `seta r_texFilterAnisoMin "16"`, `seta r_texFilterMipMode "Force Trilinear"`} {
		if !strings.Contains(config, line+"\n") {
			t.Errorf("the first config lacks the line %s", line)
		}
	}
	// each line is a setting, set once, and none a volume; the last has the right mouse button held to aim
	settings, key, _ := strings.Cut(config, "bind ")
	if key != "MOUSE2 \"+speed_throw\"\n" {
		t.Errorf("the first config's keys: %q", key)
	}
	setting := regexp.MustCompile(`^seta \w+ "[^"]*"$`)
	names := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(settings, "\n"), "\n") {
		name, _, _ := strings.Cut(strings.TrimPrefix(line, "seta "), " ")
		if !setting.MatchString(line) || names[name] || strings.HasPrefix(name, "snd_menu_") {
			t.Errorf("the first config has the line %q", line)
		}
		names[name] = true
	}
	if say := "Black Ops has no settings on this PC's Plutonium yet"; !strings.Contains(tl.out.String(), say) ||
		!strings.Contains(tl.out.String(), "3440x1440") {
		t.Errorf("the launcher didn't say %q, for the screen:\n%s", say, tl.out)
	}
	// the next game finds the config that the first one left, with what the player set in it
	write(t, file, "the player's")
	tl.out.Reset()
	tl.screen = func() (int, int, int) { return 1920, 1080, 60 }
	tl.firstSettings(titleT5)
	if got := read(t, file); got != "the player's" || tl.out.Len() != 0 {
		t.Errorf("the player's config is now %q, and the launcher said:\n%s", got, tl.out)
	}
	// a screen at the rate of its hardware, which Windows gives no number for
	if config := t5FirstConfig(1280, 720, 1); strings.Contains(config, "r_displayRefresh") ||
		!strings.Contains(config, "seta r_mode \"1280x720\"\n") {
		t.Errorf("the first config for a screen of no known rate:\n%s", config)
	}
	// nothing of Black Ops II's was written for a game of Black Ops
	if !missing(filepath.Join(tl.plutonium, filepath.FromSlash(t6Keys))) {
		t.Error("Black Ops II's keys were written for a game of Black Ops")
	}
}

// A game of Black Ops alone, which the lobby's Play local starts at its menu, gets the first config as a room's does.
func TestBlackOpsAloneFirstConfig(t *testing.T) {
	l := newFakeServer(t)
	l.play = launcherapi.Play{Player: "Ann", Titles: map[string]launcherapi.Title{launcherapi.T5: {Plutonium: 1}}}
	own := t5Copy(t, "zombie_theater")
	tl := newTestLauncher(t, "")
	tl.screen = func() (int, int, int) { return 1920, 1080, 60 }
	tl.copies = func(of *title) []string { return map[*title][]string{titleT5: {own}}[of] }
	file := filepath.Join(tl.plutonium, filepath.FromSlash(t5Config))
	var settings string // the game's config on Plutonium, as the game finds it when it starts
	start := tl.start
	tl.start = func(exe, line, dir string) (game, error) {
		data, _ := os.ReadFile(file)
		settings = string(data)
		return start(exe, line, dir)
	}
	exe := filepath.Join(tl.plutonium, filepath.FromSlash(plutonium.Bootstrapper))
	if code := tl.run(context.Background(), []string{l.link() + "&solo=1&name=Someone&of=t5"}); code != 0 ||
		len(tl.started) != 1 || tl.started[0].line != `"`+exe+`" t5sp "`+own+`" -lan +name "Ann"` {
		t.Fatalf("Play local: %d, started %+v\n%s", code, tl.started, tl.out)
	}
	if !strings.Contains(settings, "seta r_mode \"1920x1080\"\n") || !strings.Contains(settings, "seta r_noborder \"1\"\n") {
		t.Errorf("the game started with the config %q", settings)
	}
}

// Black Ops II has its window and its graphics in a profile that it writes when it is quit. While Plutonium's folder
// has none, the launcher puts the first settings on the command line of each game that it starts: a window without
// borders over the main screen, and the best of the game's graphics. Once the profile is there, it gives none. It
// writes the game's first keys, which have the key to aim held, where there are none, and leaves the player's.
func TestBlackOpsIIFirstSettings(t *testing.T) {
	tl := newTestLauncher(t, "")
	keys := filepath.Join(tl.plutonium, "storage", "t6", "players", "bindings_zm.bdg")
	profile := filepath.Join(tl.plutonium, "storage", "t6", "players", "hardware_zm.chp")
	wide := func() (int, int, int) { return 3440, 1440, 144 }
	tl.screen = wide
	for what, change := range map[string]func(){
		"a Mac":                      func() { tl.mac = "5" },
		"a screen of no known size":  func() { tl.screen = func() (int, int, int) { return 0, 0, 60 } },
		"a launcher with no screens": func() { tl.screen = nil },
	} {
		change()
		if first := tl.firstSettings(titleT6); first != "" || !missing(keys) || tl.out.Len() != 0 {
			t.Fatalf("%s: the game got first settings, or the launcher said so: %q\n%s", what, first, tl.out)
		}
		tl.mac, tl.screen = "", wide
	}
	const want = " +set r_fullscreen 2 +set r_mode 3440x1440 +set r_aaSamples 4 +set r_dofHDR 2 +set r_ssao 1" +
		" +set r_texFilterQuality 2 +set sm_spotQuality 2 +set sm_sunQuality 2"
	// the same each time, for as long as the game has left no profile
	for range 2 {
		if first := tl.firstSettings(titleT6); first != want {
			t.Errorf("the first settings: %q, not %q", first, want)
		}
	}
	if got := read(t, keys); got != "bind MOUSE2 \"+speed_throw\"\n" {
		t.Errorf("the first keys: %q", got)
	}
	if say := "Black Ops II has no settings on this PC's Plutonium yet"; !strings.Contains(tl.out.String(), say) {
		t.Errorf("the launcher didn't say %q:\n%s", say, tl.out)
	}
	// the game was quit, and wrote its profile and its keys, which the player then changed
	write(t, profile, "the game's")
	write(t, keys, "the player's")
	tl.out.Reset()
	if first := tl.firstSettings(titleT6); first != "" || read(t, keys) != "the player's" || tl.out.Len() != 0 {
		t.Errorf("a game with a profile got %q, its keys are %q, and the launcher said:\n%s", first, read(t, keys), tl.out)
	}
	// a profile with no keys beside it: the first keys are written, and the command line still has nothing
	if err := os.Remove(keys); err != nil {
		t.Fatal(err)
	}
	if first := tl.firstSettings(titleT6); first != "" || read(t, keys) != "bind MOUSE2 \"+speed_throw\"\n" {
		t.Errorf("a game with a profile and no keys got %q, and the keys %q", first, read(t, keys))
	}
	// nothing of Black Ops' was written for a game of Black Ops II, and Black Ops III gets nothing
	if first := tl.firstSettings(titleT7); first != "" || !missing(filepath.Join(tl.plutonium, filepath.FromSlash(t5Config))) {
		t.Errorf("Black Ops III got %q, or Black Ops' config was written", first)
	}
}

// The launcher starts a PC's first game of Black Ops II with the first settings on its command line, before what
// joins it to the room's game, and alone the same. A game that follows one that was quit has none.
func TestBlackOpsIIStartsWithFirstSettings(t *testing.T) {
	l := newFakeServer(t)
	l.play = launcherapi.Play{Player: "Ann", Plutonium: 1}
	tl := newTestLauncher(t, "")
	tl.screen = func() (int, int, int) { return 2560, 1440, 165 }
	own := ownCopy(t, tl)
	exe := filepath.Join(tl.plutonium, filepath.FromSlash(plutonium.Bootstrapper))
	const first = " +set r_fullscreen 2 +set r_mode 2560x1440 +set r_aaSamples 4 +set r_dofHDR 2 +set r_ssao 1" +
		" +set r_texFilterQuality 2 +set sm_spotQuality 2 +set sm_sunQuality 2"
	alone := `"` + exe + `" t6zm "` + own + `" -lan +name "Ann"`
	link := l.link() + "&solo=1&name=Someone"
	if code := tl.run(context.Background(), []string{link}); code != 0 || len(tl.started) != 1 ||
		tl.started[0].line != alone+first {
		t.Fatalf("the first game alone: %d, started %+v\n%s", code, tl.started, tl.out)
	}
	// a room's game: the settings come before the password and the address, which are the line's end
	l.mu.Lock()
	l.play = launcherapi.Play{Player: "Ann", Room: "ABCD", Plutonium: 1,
		Game: &launcherapi.Game{ID: "one", Port: l.port(), Password: "pw", Name: "Ann"}}
	l.mu.Unlock()
	tl.again("")
	if code := tl.run(context.Background(), []string{l.link()}); code != 0 || len(tl.started) != 1 ||
		!strings.HasPrefix(tl.started[0].line, alone+first+" +set password pw +connect ") {
		t.Fatalf("the first game of a room: %d, started %+v\n%s", code, tl.started, tl.out)
	}
	// the player quit the game from its menu, which wrote its profile, and the room's next game comes
	write(t, filepath.Join(tl.plutonium, filepath.FromSlash(t6Profile)), "the game's")
	l.mu.Lock()
	l.play.Game = &launcherapi.Game{ID: "two", Port: l.port(), Password: "pw", Name: "Ann"}
	l.mu.Unlock()
	tl.again("")
	if code := tl.run(context.Background(), []string{l.link()}); code != 0 || len(tl.started) != 1 ||
		!strings.HasPrefix(tl.started[0].line, alone+" +set password pw +connect ") {
		t.Fatalf("a game after one that was quit: %d, started %+v\n%s", code, tl.started, tl.out)
	}
}

// The launcher closes a game on Plutonium with the quit command of its console, at which the game saves its
// settings, and waits for it to be gone. A game that takes no line, or that runs on, is closed as any program is.
func TestClosesAGameOnPlutoniumWithQuit(t *testing.T) {
	quits := &fakeGame{}
	quits.open.Store(true)
	go func() { // the game ends at the command, as a game does
		for len(quits.typed()) == 0 {
			time.Sleep(time.Millisecond)
		}
		quits.open.Store(false)
	}()
	plutoniumGame{quits, 10 * time.Millisecond}.stop()
	if typed := quits.typed(); len(typed) != 1 || typed[0] != "quit" {
		t.Errorf("a game that the launcher closes was told %q", typed)
	}
	deaf, hangs, closed := &fakeGame{}, &fakeGame{}, &fakeGame{}
	deaf.open.Store(true)
	deaf.refuse.Store(true)
	hangs.open.Store(true)
	for what, g := range map[string]*fakeGame{"takes no line": deaf, "runs on": hangs, "was closed by its player": closed} {
		plutoniumGame{g, 10 * time.Millisecond}.stop()
		if !g.stopped.Load() || g.running() {
			t.Errorf("a game that %s is not closed", what)
		}
	}
	if typed := closed.typed(); len(typed) != 0 {
		t.Errorf("a game that its player closed was told %q", typed)
	}
}
