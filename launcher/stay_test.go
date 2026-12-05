package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"zombies/internal/launcherapi"
)

// eventually waits for ok, a few seconds at most.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

// stayingLauncher is a launcher that stays (serve) on a PC with its own copy of the game, whose games close as they
// start: starts counts them. quit ends it, and code is what its run returned.
func stayingLauncher(t *testing.T, l *fakeServer, link string, own bool) (tl *testLauncher, starts *atomic.Int32, quit func() int) {
	t.Helper()
	tl = newTestLauncher(t, "")
	if own {
		dir := filepath.Join(t.TempDir(), "Black Ops II")
		write(t, filepath.Join(dir, "zone", "all", "patch_zm.ff"), "the patch")
		write(t, filepath.Join(dir, "binkw32.dll"), "bink")
		tl.copies = func(*title) []string { return []string{dir} }
	}
	starts = &atomic.Int32{}
	tl.start = func(exe, line, dir string) (game, error) {
		starts.Add(1)
		return &fakeGame{}, nil
	}
	tl.stays = true
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- tl.run(ctx, []string{link}) }()
	return tl, starts, func() int {
		cancel()
		select {
		case code := <-done:
			return code
		case <-time.After(5 * time.Second):
			t.Fatal("the launcher did not end as it was quit")
			return -1
		}
	}
}

// A launcher that stays starts the player's game into their room's, and is there for the next: not into the game
// their own just left, until they ask for it with the room's button, and by itself into the room's next game. It
// ends as it is quit.
func TestLauncherStaysForTheNextGame(t *testing.T) {
	l := newFakeServer(t)
	game := func(id string) *launcherapi.Game {
		return &launcherapi.Game{ID: id, Port: l.port(), Password: "pw", Name: "Ann"}
	}
	l.play = launcherapi.Play{Player: "Ann", Room: "ABCD", Game: game("one")}
	tl, starts, quit := stayingLauncher(t, l, l.link(), true)
	eventually(t, "the game started into the room's", func() bool { return starts.Load() == 1 })
	time.Sleep(100 * time.Millisecond) // many times what it waits between two looks
	if n := starts.Load(); n != 1 {
		t.Fatalf("the game the player closed was started %d times, into the game it left", n)
	}
	tl.press()
	eventually(t, "the game started again as the player asked", func() bool { return starts.Load() == 2 })
	l.mu.Lock()
	l.play.Game = game("two")
	l.mu.Unlock()
	eventually(t, "the game started into the room's next game", func() bool { return starts.Load() == 3 })
	l.mu.Lock()
	l.play = launcherapi.Play{Player: "Ann"} // they left the room
	asked := len(l.ready)
	l.mu.Unlock()
	eventually(t, "the launcher still tells the server that it runs, and that the PC is ready", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.ready) > asked+2 && l.ready[len(l.ready)-1]
	})
	if code := quit(); code != 0 || starts.Load() != 3 {
		t.Errorf("quit: %d, after %d starts", code, starts.Load())
	}
	// it told the server that it was quit, as the last thing it sent. The call that it had open as it was quit, which
	// it gave up, may reach the server after that one: the order in which the server takes them is not the test.
	sent := tl.sent.calls()
	if len(sent) == 0 || sent[len(sent)-1] != "POST /launcher/stopped" {
		t.Errorf("the launcher's last calls as it was quit: %q", sent[max(0, len(sent)-3):])
	}
}

// On a Mac whose Wine has lost the Mac's main screen, a launcher starts no game: it ends with the status at which
// the script stops Wine and runs the launcher again, and reports no failure to the server, whose page would show
// one. The launcher that the script ran so starts its first game whatever Wine says of the screens, and ends in the
// same way at the game after that one. A launcher whose Wine knows the screens starts each game as ever.
func TestMacLauncherEndsForWineToStartAnew(t *testing.T) {
	for _, c := range []struct {
		what         string
		known, anew  bool
		code, starts int32
	}{{"a Wine that lost the main screen", false, false, againStatus, 0},
		{"the launcher that was run again", false, true, againStatus, 1},
		{"a Wine that knows the screens", true, false, 0, 2}} {
		l := newFakeServer(t)
		l.play = launcherapi.Play{Player: "Ann", Room: "ABCD",
			Game: &launcherapi.Game{ID: "one", Port: l.port(), Password: "pw", Name: "Ann"}}
		tl := newTestLauncher(t, "")
		ownCopy(t, tl)
		starts := &atomic.Int32{}
		tl.start = func(exe, line, dir string) (game, error) {
			starts.Add(1)
			return &fakeGame{}, nil
		}
		tl.stays, tl.mac, tl.anew = true, strconv.Itoa(macNeeds), c.anew
		tl.screens = func() bool { return c.known }
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan int, 1)
		go func() { done <- tl.run(ctx, []string{l.link()}) }()
		if c.known || c.anew {
			eventually(t, c.what+": the game started", func() bool { return starts.Load() == 1 })
			time.Sleep(100 * time.Millisecond) // the game closed, and the launcher waits for its player
			tl.press()                         // who asks for the room's game again
		}
		if c.code == 0 {
			eventually(t, c.what+": the game started again", func() bool { return starts.Load() == c.starts })
			cancel() // the player quits the launcher
		}
		select {
		case code := <-done:
			if int32(code) != c.code || starts.Load() != c.starts {
				t.Errorf("%s: the run ended with %d after %d starts\n%s", c.what, code, starts.Load(), tl.out)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the launcher did not end\n%s", c.what, tl.out)
		}
		cancel()
		l.mu.Lock()
		for _, r := range l.reports {
			if r.Failed != "" {
				t.Errorf("%s: the launcher reported a failure: %q", c.what, r.Failed)
			}
		}
		// A launcher that ends for Wine says so last, for the room's button.
		if n := len(l.reports); c.code == againStatus && (n == 0 || l.reports[n-1].Doing != restarting) {
			t.Errorf("%s: the launcher's reports, of which the last is to say that Wine starts again: %+v", c.what, l.reports)
		}
		l.mu.Unlock()
		if lost := strings.Contains(tl.out.String(), "Wine starts again"); lost != (c.code == againStatus) {
			t.Errorf("%s: the log says that Wine starts again: %v\n%s", c.what, lost, tl.out)
		}
	}
}

// A launcher that stays ends for Wine to start anew at a press that asks for another game than its link did: here to
// play alone, where the link was a room's. The launcher that the script then runs, with the first one's link, goes
// on with that press, and starts the game alone. One that finds nothing left starts with what its link asks for.
func TestMacLauncherGoesOnWithThePressOnceWineStartedAnew(t *testing.T) {
	l := newFakeServer(t)
	l.play = launcherapi.Play{Player: "Ann"}
	tl := newTestLauncher(t, "")
	ownCopy(t, tl)
	starts := &atomic.Int32{}
	var line atomic.Value
	tl.start = func(exe, with, dir string) (game, error) {
		line.Store(with)
		starts.Add(1)
		return &fakeGame{}, nil
	}
	known := &atomic.Bool{}
	known.Store(true)
	tl.stays, tl.mac, tl.screens = true, strconv.Itoa(macNeeds), known.Load
	run := func() (done chan int, quit func()) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		done = make(chan int, 1)
		go func() { done <- tl.run(ctx, []string{l.link()}) }()
		return done, cancel
	}
	ended := func(what string, done chan int) int {
		t.Helper()
		select {
		case code := <-done:
			return code
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the launcher did not end\n%s", what, tl.out)
			return -1
		}
	}
	done, _ := run()
	eventually(t, "the launcher got the PC ready", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.ready) > 0 && l.ready[len(l.ready)-1]
	})
	// the Mac's main screen is unplugged, and the player presses Launch game for a map
	known.Store(false)
	link, _ := parseLink(l.link())
	press := link
	press.solo, press.of, press.mapName = true, "t6", "zm_transit"
	notePress(tl.home, press)
	tl.solo <- struct{}{}
	if code := ended("the press", done); code != againStatus || starts.Load() != 0 {
		t.Fatalf("the press: the run ended with %d after %d starts\n%s", code, starts.Load(), tl.out)
	}
	// the script runs the launcher again, with the same link
	tl.again("")
	tl.anew = true
	done, quit := run()
	eventually(t, "the game started alone", func() bool { return starts.Load() == 1 })
	if with, _ := line.Load().(string); !strings.HasSuffix(with, ` -lan +name "Ann"`) {
		t.Errorf("the game started with %q, and not alone", with)
	}
	if _, err := os.Stat(againNote(tl.home, link)); !os.IsNotExist(err) {
		t.Errorf("the note of what the first launcher was asked is still there: %v", err)
	}
	quit()
	if code := ended("quitting", done); code != 0 {
		t.Errorf("quitting: the run ended with %d\n%s", code, tl.out)
	}
	if solo, asked := leftOff(tl.home, link); solo || asked != link {
		t.Errorf("with nothing left, the launcher goes on with %+v, alone: %v", asked, solo)
	}
}

// A try reports its failure, and the next try takes it back. A try with no failure to take back reports nothing: a
// report takes the place of the one before it, and the server is to keep what a launcher that ended for Wine to
// start anew said that it does, until the launcher that was run again has a step of its own to say.
func TestOnlyAFailureThatChangesIsReported(t *testing.T) {
	l := newFakeServer(t)
	s := newServer(link{base: l.srv.URL, key: l.key}, newClient())
	s.started.Store(true)
	ctx := context.Background()
	s.fail(ctx, "", false)
	s.fail(ctx, "No game.", false)
	s.fail(ctx, "No game.", false)
	s.fail(ctx, "", false)
	s.fail(ctx, "", false)
	l.mu.Lock()
	defer l.mu.Unlock()
	if want := []launcherapi.Report{{Failed: "No game."}, {}}; !slices.Equal(l.reports, want) {
		t.Errorf("the reports: %+v, and not %+v", l.reports, want)
	}
}

// screensTestEnv has the tests' own program stand in for the launcher's when that is asked about the screens
// (screensArg): it ends at once with the exit status that the variable names, and runs no test (TestMain). A stand-in
// that is a script would run on Linux alone, and the launcher is a Windows program.
const screensTestEnv = "ZOMBIES_TEST_SCREENS"

func TestMain(m *testing.M) {
	if status, err := strconv.Atoi(os.Getenv(screensTestEnv)); err == nil && len(os.Args) == 2 && os.Args[1] == screensArg {
		os.Exit(status)
	}
	os.Exit(m.Run())
}

// Only the answer of the launcher's own program says that Wine has lost the main screen (screensAsked): not a
// program that failed, one that Windows ended, or none.
func TestScreensAsked(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for status, known := range map[int]bool{0: true, 1: true, 2: true, againStatus: false} {
		t.Setenv(screensTestEnv, strconv.Itoa(status))
		if screensAsked(exe) != known {
			t.Errorf("a program that ends with %d: Wine knows the screens: %v", status, !known)
		}
	}
	if !screensAsked(filepath.Join(t.TempDir(), "none")) {
		t.Error("with no program to ask, Wine has lost the screens")
	}
}

// What a launcher that stays fails at is the server's to show, in the player's page; a new try says it no more. The
// launcher stays through it, for the player to try again with the room's button.
func TestStayingLauncherTellsTheServerWhatFailed(t *testing.T) {
	l := newFakeServer(t)
	// a server whose game files have a program that isn't the game's, which the player has the launcher download
	l.play = launcherapi.Play{Player: "Ann", Room: "ABCD", Downloads: true}
	l.files = map[string]string{"binkw32.dll": "bink", "zone/all/patch_zm.ff": "the patch", "ext.dll": "someone's library"}
	failures := func() (n int, last launcherapi.Report) {
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, r := range l.reports {
			if r.Failed != "" {
				n++
			}
		}
		if len(l.reports) > 0 {
			last = l.reports[len(l.reports)-1]
		}
		return n, last
	}
	// tries counts the launcher's tries: each begins with a report that it is updating Plutonium
	tries := func() int {
		l.mu.Lock()
		defer l.mu.Unlock()
		n := 0
		for _, r := range l.reports {
			if r.Doing == "Updating Plutonium" {
				n++
			}
		}
		return n
	}
	tl, starts, quit := stayingLauncher(t, l, l.download(), false)
	eventually(t, "the server was told what failed", func() bool { n, _ := failures(); return n == 1 })
	if _, last := failures(); !strings.Contains(last.Failed, "Black Ops II") || strings.Contains(last.Failed, "\n\n") {
		t.Errorf("what failed, as the server was told: %q", last.Failed)
	}
	// the launcher does not try again by itself, though its player is still in the room
	time.Sleep(200 * time.Millisecond)
	if n, _ := failures(); n != 1 || tries() != 1 {
		t.Fatalf("with nothing pressed, the launcher tried %d times and reported %d failures", tries(), n)
	}
	tl.press()
	eventually(t, "it tried again as the player asked, and failed again", func() bool { n, _ := failures(); return n == 2 })
	l.mu.Lock()
	cleared := false
	for i, r := range l.reports {
		if r.Failed != "" && i+1 < len(l.reports) && l.reports[i+1].Failed == "" {
			cleared = true
		}
	}
	l.mu.Unlock()
	if !cleared {
		t.Error("the new try did not take back what the last one failed at")
	}
	if code := quit(); code != 0 || starts.Load() != 0 {
		t.Errorf("quit: %d, after %d starts", code, starts.Load())
	}
}

// A launcher whose player has had no page of the server open, and been in no Black Ops II room, for a while closes
// its call to the server, says that it rests, and sends nothing until the player presses a room's button. While a
// page of theirs is open, or they are in a room, it keeps the call open.
func TestStayingLauncherRestsOutsideARoom(t *testing.T) {
	l := newFakeServer(t)
	l.play = launcherapi.Play{Player: "Ann", Page: true}
	asked := func() int {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.ready)
	}
	// quiet reports whether the launcher made no call for a while
	quiet := func() bool {
		n := asked()
		time.Sleep(100 * time.Millisecond)
		return asked() == n
	}
	own := filepath.Join(t.TempDir(), "Black Ops II")
	write(t, filepath.Join(own, "zone", "all", "patch_zm.ff"), "the patch")
	write(t, filepath.Join(own, "binkw32.dll"), "bink")
	tl := newTestLauncher(t, "")
	tl.copies = func(*title) []string { return []string{own} }
	tl.stays, tl.away = true, 50*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- tl.run(ctx, []string{l.link()}) }()
	eventually(t, "the launcher asked what to play", func() bool { return asked() > 0 })
	time.Sleep(200 * time.Millisecond) // four times away
	if quiet() {
		t.Fatal("the launcher rested with a page of its player's open")
	}
	// the page closes
	l.mu.Lock()
	l.play.Page = false
	l.mu.Unlock()
	eventually(t, "the launcher rests, its player in no room and with no page open", quiet)
	l.mu.Lock()
	rests := l.rests
	l.mu.Unlock()
	if rests != 1 {
		t.Errorf("the launcher said %d times that it rests", rests)
	}
	// the player is in a room now, which a launcher that rests does not hear of
	l.mu.Lock()
	l.play = launcherapi.Play{Player: "Ann", Room: "ABCD"}
	l.mu.Unlock()
	if !quiet() {
		t.Fatal("the launcher called the server while it rested")
	}
	// the room's button wakes it, and in the room it does not rest
	n := asked()
	tl.press()
	eventually(t, "the launcher asks the server again", func() bool { return asked() > n })
	time.Sleep(200 * time.Millisecond)
	if quiet() {
		t.Error("the launcher rested with its player in a room")
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("quit: %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the launcher did not end as it was quit")
	}
}

// A server that knows the player no more ends the launcher: their page starts it again.
func TestStayingLauncherEndsForAnUnknownPlayer(t *testing.T) {
	l := newFakeServer(t)
	l.play = launcherapi.Play{Player: "Ann"}
	tl := newTestLauncher(t, "")
	tl.stays = true
	done := make(chan int, 1)
	go func() {
		done <- tl.run(context.Background(), []string{strings.Replace(l.link(), l.key, "ffffffffffffffff", 1)})
	}()
	select {
	case code := <-done:
		if code == 0 {
			t.Errorf("the run: %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the launcher stayed for a server that doesn't know its player")
	}
}

// The room's button says what a launcher that stays does with the player's game: the game launches, or the game that
// runs joins the room's game. Once the server has the game in, the launcher says nothing, and when the game is out of
// the room's game again, the button asks to join again, which has the game that runs join it.
func TestStayingLauncherSaysWhatItDoes(t *testing.T) {
	l := newFakeServer(t)
	gameOf := func(id string, up bool) *launcherapi.Game {
		return &launcherapi.Game{ID: id, Port: l.port(), Password: "pw", Name: "Ann", Up: up}
	}
	l.play = launcherapi.Play{Player: "Ann", Room: "ABCD", Game: gameOf("one", true), Plutonium: 1}
	tl := newTestLauncher(t, "")
	dir := filepath.Join(t.TempDir(), "Black Ops II")
	write(t, filepath.Join(dir, "zone", "all", "patch_zm.ff"), "the patch")
	write(t, filepath.Join(dir, "binkw32.dll"), "bink")
	tl.copies = func(*title) []string { return []string{dir} }
	g, _, quit := stayWithTray(t, tl, l.link(), true)
	set := func(change func(play *launcherapi.Play)) {
		l.mu.Lock()
		change(&l.play)
		l.mu.Unlock()
	}
	// says waits until what the launcher last reported doing is what
	says := func(when, what string) {
		t.Helper()
		eventually(t, when+": the launcher says "+strconv.Quote(what), func() bool {
			l.mu.Lock()
			defer l.mu.Unlock()
			return len(l.reports) > 0 && l.reports[len(l.reports)-1].Doing == what
		})
	}
	eventually(t, "the game started", func() bool { return g.count() == 1 })
	g.mu.Lock()
	first := g.all[0]
	g.mu.Unlock()
	// the room's game is up: the game is asked to join it from its console too, and the button says what it said
	eventually(t, "the game asked its room's game to let it in", func() bool { return len(first.typed()) == 1 })
	says("the game launches", "Launching the game")
	set(func(play *launcherapi.Play) { play.InGame, play.Game = true, nil })
	says("the game is in", "")
	set(func(play *launcherapi.Play) { play.InGame = false }) // game over: the room is open
	set(func(play *launcherapi.Play) { play.Game = gameOf("two", false) })
	says("the room's next game starts", "Joining the game")
	set(func(play *launcherapi.Play) { play.Game = gameOf("two", true) })
	eventually(t, "the game joined the next game", func() bool { return len(first.typed()) == 2 })
	says("the game joins the next game", "Joining the game")
	set(func(play *launcherapi.Play) { play.InGame, play.Game = true, nil })
	says("the game is in the next game", "")
	set(func(play *launcherapi.Play) { play.InGame, play.Game = false, gameOf("two", true) }) // it went back to its menu
	time.Sleep(100 * time.Millisecond)
	says("the game is out of the room's game", "")
	tl.press() // Join the game
	eventually(t, "the game joined again", func() bool { return len(first.typed()) == 3 })
	says("the game joins again", "Joining the game")
	if g.count() != 1 || first.stopped.Load() {
		t.Errorf("the launcher started %d games, and closed the first: %v", g.count(), first.stopped.Load())
	}
	quit()
}

// A game of Black Ops II asks its room's game once to let it in, as it starts, and never again: when the room's game
// is not up by then, the game is not in it, however long it waits. So the launcher has the game ask from its console
// once the room's game is up, and again a while later for as long as the server doesn't have the game in it, a few
// times in all. Once the server has the game in, the launcher has it ask no more. Nor does it while the room's game
// has the game on its way in, where a game that asks starts over: not by itself, and not when the player asks. It
// asks again once the room's game has nothing of the game any more.
func TestAsksAgainUntilTheGameIsIn(t *testing.T) {
	for _, c := range []struct {
		what    string
		in      bool // the server has the game in after its first ask
		joining bool // the room's game has the game after its first ask, on its way in
		asks    int
	}{{"a game that never gets in", false, false, joinTries}, {"a game that is in after its first ask", true, false, 1},
		{"a game that is on its way in after its first ask", false, true, 1}} {
		l := newFakeServer(t)
		gameOf := func(up bool) *launcherapi.Game {
			return &launcherapi.Game{ID: "one", Port: l.port(), Password: "pw", Name: "Ann", Up: up}
		}
		l.play = launcherapi.Play{Player: "Ann", Room: "ABCD", Game: gameOf(false), Plutonium: 1}
		tl := newTestLauncher(t, "")
		tl.joinEvery = 150 * time.Millisecond
		dir := filepath.Join(t.TempDir(), "Black Ops II")
		write(t, filepath.Join(dir, "zone", "all", "patch_zm.ff"), "the patch")
		write(t, filepath.Join(dir, "binkw32.dll"), "bink")
		tl.copies = func(*title) []string { return []string{dir} }
		g, _, quit := stayWithTray(t, tl, l.link(), true)
		set := func(change func(play *launcherapi.Play)) {
			l.mu.Lock()
			change(&l.play)
			l.mu.Unlock()
		}
		eventually(t, c.what+": the game started", func() bool { return g.count() == 1 })
		g.mu.Lock()
		first := g.all[0]
		g.mu.Unlock()
		time.Sleep(100 * time.Millisecond)
		if typed := first.typed(); len(typed) != 0 {
			t.Fatalf("%s: it was told %q before the room's game was up", c.what, typed)
		}
		set(func(play *launcherapi.Play) { play.Game = gameOf(true) })
		eventually(t, c.what+": the game asked the room's game, once that was up", func() bool { return len(first.typed()) >= 1 })
		joining := func(on bool) {
			set(func(play *launcherapi.Play) {
				play.Game = gameOf(true)
				play.Game.Joining = on
			})
		}
		switch {
		case c.in:
			set(func(play *launcherapi.Play) { play.InGame, play.Game = true, nil })
		case c.joining:
			joining(true)
		default:
			eventually(t, c.what+": the game asked again", func() bool { return len(first.typed()) == joinTries })
		}
		time.Sleep(500 * time.Millisecond) // more than three times what the launcher waits before it asks again
		typed := first.typed()
		if len(typed) != c.asks || slices.ContainsFunc(typed, func(line string) bool {
			return line != "password pw;connect 127.0.0.1:"+strconv.Itoa(l.port())
		}) {
			t.Errorf("%s: it was told %q, not the line that joins %d times", c.what, typed, c.asks)
		}
		if c.joining {
			tl.press() // Join the game
			time.Sleep(300 * time.Millisecond)
			if typed := first.typed(); len(typed) != c.asks {
				t.Errorf("%s: it was told %q when the player asked", c.what, typed)
			}
			joining(false) // the room's game dropped the game
			eventually(t, c.what+": the game asked again, once the room's game had nothing of it", func() bool {
				return len(first.typed()) == c.asks+1
			})
		}
		if g.count() != 1 || first.stopped.Load() {
			t.Errorf("%s: the launcher started %d games, and closed the first: %v", c.what, g.count(), first.stopped.Load())
		}
		quit()
	}
}

// When a room's game ends with the player's game in it, the server says so a moment before it quits the game
// (Play.Leave), and the launcher has the player's game leave first, with its console's disconnect: once for a game.
func TestLeavesTheRoomsGameThatEnds(t *testing.T) {
	l := newFakeServer(t)
	l.play = launcherapi.Play{Player: "Ann", Room: "ABCD", Plutonium: 1,
		Game: &launcherapi.Game{ID: "one", Port: l.port(), Password: "pw", Name: "Ann"}}
	tl := newTestLauncher(t, "")
	dir := filepath.Join(t.TempDir(), "Black Ops II")
	write(t, filepath.Join(dir, "zone", "all", "patch_zm.ff"), "the patch")
	write(t, filepath.Join(dir, "binkw32.dll"), "bink")
	tl.copies = func(*title) []string { return []string{dir} }
	g, _, quit := stayWithTray(t, tl, l.link(), true)
	set := func(change func(play *launcherapi.Play)) {
		l.mu.Lock()
		change(&l.play)
		l.mu.Unlock()
	}
	eventually(t, "the game started", func() bool { return g.count() == 1 })
	g.mu.Lock()
	first := g.all[0]
	g.mu.Unlock()
	set(func(play *launcherapi.Play) { play.InGame, play.Game = true, nil })
	time.Sleep(100 * time.Millisecond)
	if typed := first.typed(); len(typed) != 0 {
		t.Fatalf("the game was told %q while it was in the room's game", typed)
	}
	set(func(play *launcherapi.Play) { play.Leave = true }) // game over, and its end has played out
	eventually(t, "the game left the room's game", func() bool { return slices.Equal(first.typed(), []string{leaveLine}) })
	set(func(play *launcherapi.Play) { play.InGame, play.Leave = false, false }) // the room's game is gone
	time.Sleep(100 * time.Millisecond)
	// the room's next game ends the same way
	set(func(play *launcherapi.Play) { play.InGame, play.Leave = true, true })
	eventually(t, "the game left the room's next game", func() bool {
		return slices.Equal(first.typed(), []string{leaveLine, leaveLine})
	})
	if g.count() != 1 || first.stopped.Load() {
		t.Errorf("the launcher started %d games, and closed the first: %v", g.count(), first.stopped.Load())
	}
	quit()
}
