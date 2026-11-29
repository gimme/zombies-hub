package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// The zones of the server's maps, in these tests: Origins comes with a map pack, and TranZit with the game.
const tomb, transit = "zone/all/zm_tomb.ff", "zone/all/zm_transit.ff"

// packs is a server that sends game files with both maps, and has a game in room ABCD on the map in the zone needs.
// game is the game's ID, or "-" for a room that still waits for its players.
func packs(t *testing.T, needs, game string) *fakeServer {
	l := downloading(t, game)
	l.files[transit] = "TranZit"
	l.play.Zones, l.play.Needs = []string{tomb, transit}, needs
	if game == "-" {
		l.play.Game = nil
	}
	return l
}

// said returns which zones the launcher last said the game folder has: "-" when it said nothing of the folder.
func (l *fakeServer) said() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.has) == 0 {
		return "-"
	}
	return l.has[len(l.has)-1]
}

// withoutPack makes a copy of the game that has TranZit, and not Origins: a copy without the map's pack.
func withoutPack(t *testing.T, dir string) string {
	t.Helper()
	copyOf(t, dir)
	write(t, filepath.Join(dir, filepath.FromSlash(transit)), "TranZit")
	return dir
}

// A copy of the game without a map's pack lacks the map's zone. The launcher plays from the copy as it is, asks
// nothing and downloads nothing, and tells the server which of its zones the folder has, for the room to say. The
// room's button then says Download, whose link has the launcher download the server's game files, which have the map,
// and play from them from then on. The player's own copy stays as it was.
func TestCopyWithoutTheRoomsMap(t *testing.T) {
	root := t.TempDir()
	own := withoutPack(t, filepath.Join(root, "Games", titleT6.folder))
	l := packs(t, transit, "")
	tl := newTestLauncher(t, "")
	d := answer(tl, true)
	tl.copies = func(*title) []string { return []string{own} }
	run := func(what, link, from string) {
		t.Helper()
		tl.again("")
		if code := tl.run(context.Background(), []string{link}); code != 0 || len(tl.started) != 1 ||
			!strings.Contains(tl.started[0].line, `t6zm "`+from+`" -lan`) {
			t.Fatalf("%s: %d, started %+v\n%s", what, code, tl.started, tl.out)
		}
		if n, picked, told := d.seen(); n+picked+told != 0 {
			t.Fatalf("%s: the launcher asked the player %d questions, %d folders, and told them %d things", what, n,
				picked, told)
		}
	}
	files := filepath.Join(tl.home, "t6")
	needs := func(zone string) {
		l.mu.Lock()
		l.play.Needs = zone
		l.mu.Unlock()
	}

	// a room on a map that the copy has
	run("a map the copy has", l.link(), own)
	// a room on a map that the copy lacks: the room's button, which says Download where the server sends game files,
	// but not that one: nothing is downloaded
	needs(tomb)
	run("a map the copy lacks", l.link(), own)
	if c := configOf(tl); c.T6 != "" || isFile(filepath.Join(files, "binkw32.dll")) {
		t.Errorf("a run that no Download started: the config has %+v, or the launcher downloaded the game files", c)
	}
	// the room's Download: the launcher downloads the server's game files, and uses them from then on, and the
	// player's own copy is as it was
	run("Download", l.download(), files)
	if c := configOf(tl); c.T6 != "none" || read(t, filepath.Join(files, filepath.FromSlash(tomb))) != "Origins" ||
		isFile(filepath.Join(own, filepath.FromSlash(tomb))) {
		t.Errorf("Download: the config has %+v, or the player's own copy was changed", c)
	}
	run("Download, then the next run", l.link(), files)

	// a server that sends no game files has none to offer: its Download, were there one, plays the copy as it is
	l.mu.Lock()
	l.play.Downloads = false
	l.mu.Unlock()
	tl = newTestLauncher(t, "")
	d = answer(tl, true)
	tl.copies = func(*title) []string { return []string{own} }
	run("a server that sends no game files", l.download(), own)
}

// While the player's copy lacks the room's map, the room's button says Download. A press of it starts the launcher's
// run again, and that run downloads the server's game files. Any other press downloads nothing.
func TestMissingMapDownloadsAtItsButton(t *testing.T) {
	own := withoutPack(t, filepath.Join(t.TempDir(), "Games", titleT6.folder))
	l := packs(t, tomb, "-")
	tl := newTestLauncher(t, "")
	d := answer(tl, true)
	tl.copies = func(*title) []string { return []string{own} }
	_, _, quit := stayWithTray(t, tl, l.link(), false)
	defer quit()
	eventually(t, "the launcher said that the folder has TranZit alone, and that the PC is ready", func() bool {
		l.mu.Lock()
		ready := len(l.ready) > 0 && l.ready[len(l.ready)-1]
		l.mu.Unlock()
		n, done := l.checks()
		return l.said() == transit && ready && n == 1 && done
	})
	files := filepath.Join(tl.home, "t6")
	// a press of another button: no note of a Download
	first, err := parseLink(l.link())
	if err != nil {
		t.Fatal(err)
	}
	notePress(tl.home, first)
	tl.press()
	eventually(t, "the run that the press started saw to the game files", func() bool {
		n, done := l.checks()
		return n == 2 && done
	})
	if isFile(filepath.Join(files, "binkw32.dll")) {
		t.Fatal("a press that was not of a Download downloaded the game files")
	}
	// the room's Download
	get, err := parseLink(l.download())
	if err != nil {
		t.Fatal(err)
	}
	notePress(tl.home, get)
	eventually(t, "the launcher downloaded the server's game files, and said that the folder has both maps", func() bool {
		tl.press()
		return l.said() == tomb+","+transit && isFile(filepath.Join(files, filepath.FromSlash(tomb)))
	})
	if n, picked, told := d.seen(); n+picked+told != 0 || configOf(tl).T6 != "none" {
		t.Errorf("after the press: %d questions, %d folders, %d messages, config %+v", n, picked, told, configOf(tl))
	}
}

// download is the link of a Download button of the server's page, for its player.
func (l *fakeServer) download() string { return l.link() + "&get=1" }

// checks returns how many runs of the launcher got as far as the game files, as its reports to the server say, and
// whether the last of them has seen to them: it reports no step and no download.
func (l *fakeServer) checks() (runs int, done bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range l.reports {
		if r.Doing == checking {
			runs++
		}
	}
	n := len(l.reports)
	return runs, n > 0 && l.reports[n-1].Doing == "" && !l.reports[n-1].Running
}
