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
// them. Where the server's host has the project's keys on, the config has them too: the key to aim held, the mouse's
// fourth button for the knife, Q to switch weapons, E to use, F for the tactical grenade, Ctrl and C to change stance,
// and 1 free. Where the host has not, the config has no key, and the game starts with its own.
// The game then takes neither the config of the player's own copy nor the settings that it picks itself. A config
// that is there stays as it is. A Mac gets none, whose script writes its own, nor does a PC whose screen Windows says
// nothing of.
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
		if first := tl.firstSettings(titleT5, true); first != "" || !missing(file) || tl.out.Len() != 0 {
			t.Fatalf("%s: a first config was written, or the launcher said so: %q\n%s", what, first, tl.out)
		}
		tl.mac, tl.screen = "", wide
	}
	if first := tl.firstSettings(titleT5, true); first != "" {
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
	// each line is a setting, set once, and none a volume; the last ones are the keys: the right mouse button held
	// to aim, the mouse's fourth button for the knife, which leaves V its key too, Q to switch weapons in the place of
	// 1, which it frees, E to use in the place of F, F for the tactical grenade, which leaves 4 its key too, and Ctrl
	// and C to change stance. The d-pad's slots stay on the game's own keys
	settings, keys, _ := strings.Cut(config, "bind ")
	if keys != "MOUSE2 \"+speed_throw\"\nbind MOUSE4 \"+melee\"\nbind Q \"weapnext\"\nbind E \"+activate\"\n"+
		"bind F \"+smoke\"\nbind CTRL \"+stance\"\nbind C \"+stance\"\nunbind 1\n" {
		t.Errorf("the first config's keys: %q", keys)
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
		!strings.Contains(tl.out.String(), "3440x1440") || !strings.Contains(tl.out.String(), "Its keys are the server's") {
		t.Errorf("the launcher didn't say %q, for the screen, with the keys:\n%s", say, tl.out)
	}
	// the next game finds the config that the first one left, with what the player set in it
	write(t, file, "the player's")
	tl.out.Reset()
	tl.screen = func() (int, int, int) { return 1920, 1080, 60 }
	tl.firstSettings(titleT5, true)
	if got := read(t, file); got != "the player's" || tl.out.Len() != 0 {
		t.Errorf("the player's config is now %q, and the launcher said:\n%s", got, tl.out)
	}
	// a server whose host left the project's keys off: the first config has the same settings and no key, so the game
	// starts with its own, and the launcher says nothing of keys
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	tl.firstSettings(titleT5, false)
	if plain := read(t, file); hasKeys(plain) ||
		plain != strings.NewReplacer("3440x1440", "1920x1080", "144 Hz", "60 Hz").Replace(settings) ||
		strings.Contains(tl.out.String(), "keys") {
		t.Errorf("the first config of a server without the keys: %q, and the launcher said:\n%s", plain, tl.out)
	}
	// a screen at the rate of its hardware, which Windows gives no number for
	if config := t5FirstConfig(1280, 720, 1, true); strings.Contains(config, "r_displayRefresh") ||
		!strings.Contains(config, "seta r_mode \"1280x720\"\n") {
		t.Errorf("the first config for a screen of no known rate:\n%s", config)
	}
	// nothing of Black Ops II's was written for a game of Black Ops
	if !missing(filepath.Join(tl.plutonium, filepath.FromSlash(t6Keys))) {
		t.Error("Black Ops II's keys were written for a game of Black Ops")
	}
}

// A game of Black Ops alone, which the lobby's Play local starts at its menu, gets the first config as a room's does,
// with the project's keys of a server whose host has them on.
func TestBlackOpsAloneFirstConfig(t *testing.T) {
	l := newFakeServer(t)
	l.play = launcherapi.Play{Player: "Ann", SensibleKeybinds: true,
		Titles: map[string]launcherapi.Title{launcherapi.T5: {Plutonium: 1}}}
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
	if !strings.Contains(settings, "seta r_mode \"1920x1080\"\n") ||
		!strings.Contains(settings, "seta r_noborder \"1\"\n") ||
		!strings.HasSuffix(settings, "bind CTRL \"+stance\"\nbind C \"+stance\"\nunbind 1\n") {
		t.Errorf("the game started with the config %q", settings)
	}
}

// Black Ops II has its window and its graphics in a profile that it writes when it is quit. While Plutonium's folder
// has none, the launcher puts the first settings on the command line of each game that it starts: a window without
// borders over the main screen, and the best of the game's graphics. Once the profile is there, it gives none. Where
// the server's host has the project's keys on, it writes the game's first keys, which are those of Black Ops' first
// config that this game lacks: the key to aim held, the mouse's fourth button for the knife, Q to switch weapons, E to
// use, F for the tactical grenade, and Ctrl to change stance. It frees no key, as this game's file of keys can't. It
// writes them where there are none, whatever the screen, and leaves the player's. Where the host has not, it writes
// none.
func TestBlackOpsIIFirstSettings(t *testing.T) {
	tl := newTestLauncher(t, "")
	keys := filepath.Join(tl.plutonium, "storage", "t6", "players", "bindings_zm.bdg")
	profile := filepath.Join(tl.plutonium, "storage", "t6", "players", "hardware_zm.chp")
	wide := func() (int, int, int) { return 3440, 1440, 144 }
	tl.screen = wide
	const want = " +set r_fullscreen 2 +set r_mode 3440x1440 +set r_aaSamples 4 +set r_dofHDR 2 +set r_ssao 1" +
		" +set r_texFilterQuality 2 +set sm_spotQuality 2 +set sm_sunQuality 2"
	const wantKeys = "bind MOUSE2 \"+speed_throw\"\nbind MOUSE4 \"+melee\"\nbind Q \"weapnext\"\n" +
		"bind E \"+activate\"\nbind F \"+smoke\"\nbind CTRL \"+stance\"\n"
	for what, change := range map[string]func(){
		"a Mac":                      func() { tl.mac = "5" },
		"a screen of no known size":  func() { tl.screen = func() (int, int, int) { return 0, 0, 60 } },
		"a launcher with no screens": func() { tl.screen = nil },
	} {
		change()
		// neither a window nor graphics, and no word of them; the keys all the same, which need no screen
		if first := tl.firstSettings(titleT6, true); first != "" || read(t, keys) != wantKeys || tl.out.Len() != 0 {
			t.Fatalf("%s: the game got %q, the keys %q, and the launcher said:\n%s", what, first, read(t, keys), tl.out)
		}
		if err := os.Remove(keys); err != nil {
			t.Fatal(err)
		}
		tl.mac, tl.screen = "", wide
	}
	// a server whose host left the project's keys off: the first settings, and no key
	if first := tl.firstSettings(titleT6, false); first != want || !missing(keys) ||
		strings.Contains(tl.out.String(), "keys") {
		t.Errorf("the first settings of a server without the keys: %q, and the launcher said:\n%s", first, tl.out)
	}
	tl.out.Reset()
	// the same each time, for as long as the game has left no profile
	for range 2 {
		if first := tl.firstSettings(titleT6, true); first != want {
			t.Errorf("the first settings: %q, not %q", first, want)
		}
	}
	if got := read(t, keys); got != wantKeys {
		t.Errorf("the first keys: %q", got)
	}
	if say := "Black Ops II has no settings on this PC's Plutonium yet"; !strings.Contains(tl.out.String(), say) ||
		!strings.Contains(tl.out.String(), "Its keys are the server's") {
		t.Errorf("the launcher didn't say %q, with the keys:\n%s", say, tl.out)
	}
	// the game was quit, and wrote its profile and its keys, which the player then changed
	write(t, profile, "the game's")
	write(t, keys, "the player's")
	tl.out.Reset()
	if first := tl.firstSettings(titleT6, true); first != "" || read(t, keys) != "the player's" || tl.out.Len() != 0 {
		t.Errorf("a game with a profile got %q, its keys are %q, and the launcher said:\n%s", first, read(t, keys), tl.out)
	}
	// a profile with no keys beside it: the first keys are written, and the command line still has nothing
	if err := os.Remove(keys); err != nil {
		t.Fatal(err)
	}
	if first := tl.firstSettings(titleT6, true); first != "" || read(t, keys) != wantKeys {
		t.Errorf("a game with a profile and no keys got %q, and the keys %q", first, read(t, keys))
	}
	// nothing of Black Ops' was written for a game of Black Ops II, and Black Ops III gets nothing of Plutonium's
	if first := tl.firstSettings(titleT7, true); first != "" || !missing(filepath.Join(tl.plutonium, filepath.FromSlash(t5Config))) {
		t.Errorf("Black Ops III got %q, or Black Ops' config was written", first)
	}
}

// On a Mac the script that runs the launcher writes Black Ops' first config, with no key, and the launcher adds the
// project's default keys to it where the server's host has them on, for as long as the game has written no config of
// its own, which has every key. It gives neither game a window or graphics there, and says nothing.
func TestBlackOpsFirstKeysOnAMac(t *testing.T) {
	tl := newTestLauncher(t, "")
	tl.mac = "5"
	tl.screen = func() (int, int, int) { return 3440, 1440, 144 }
	config := filepath.Join(tl.plutonium, filepath.FromSlash(t5Config))
	const scripts = "seta com_first_time_pc \"0\"\nseta sm_enable \"0\"\n"
	write(t, config, scripts)
	// a server whose host left the keys off: the script's config stays as it is
	if first := tl.firstSettings(titleT5, false); first != "" || read(t, config) != scripts {
		t.Fatalf("on a Mac, without the keys: the game got %q, and its config is %q", first, read(t, config))
	}
	const keys = "bind MOUSE2 \"+speed_throw\"\nbind MOUSE4 \"+melee\"\nbind Q \"weapnext\"\nbind E \"+activate\"\n" +
		"bind F \"+smoke\"\nbind CTRL \"+stance\"\nbind C \"+stance\"\nunbind 1\n"
	// with them: the keys once, after the script's settings
	for range 2 {
		if first := tl.firstSettings(titleT5, true); first != "" || read(t, config) != scripts+keys {
			t.Fatalf("on a Mac, with the keys: the game got %q, and its config is %q", first, read(t, config))
		}
	}
	// the game has written its config since, with every key, one of which the player changed
	const games = "unbindall\nbind F \"+activate\"\nseta sm_enable \"1\"\n"
	write(t, config, games)
	if tl.firstSettings(titleT5, true); read(t, config) != games || tl.out.Len() != 0 {
		t.Errorf("on a Mac, the game's own config is now %q, and the launcher said:\n%s", read(t, config), tl.out)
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
