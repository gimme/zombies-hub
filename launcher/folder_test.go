package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"zombies/internal/launcherapi"
)

// dialogs is the player at a launcher with no window: they answer its dialogs as the lists say, in turn. picks are
// the folders they choose in the folder picker ("" cancels), choices their answers in task dialogs (-1 cancels), and
// confirms their answers to yes-or-no questions. A list that has run out cancels. asked has each question, titles
// each picker's title, and told each message. The menu's dialogs run beside the run, so the lists have a lock.
type dialogs struct {
	mu       sync.Mutex
	picks    []string
	choices  []int
	confirms []bool
	asked    []string
	answers  [][]string // each task dialog's answers
	titles   []string
	told     []string
}

// answer makes tl a launcher with no window, whose dialogs d answers. tasks says whether its build has task dialogs.
func answer(tl *testLauncher, tasks bool) *dialogs {
	d := &dialogs{}
	tl.boxes = true
	tl.pick = func(title string) (string, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.titles = append(d.titles, title)
		if len(d.picks) == 0 {
			return "", nil
		}
		dir := d.picks[0]
		d.picks = d.picks[1:]
		return dir, nil
	}
	tl.choose = nil
	if tasks {
		tl.choose = func(question string, answers []string) int {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.asked, d.answers = append(d.asked, question), append(d.answers, answers)
			if len(d.choices) == 0 {
				return -1
			}
			n := d.choices[0]
			d.choices = d.choices[1:]
			return n
		}
	}
	tl.confirm = func(question string) bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.asked = append(d.asked, question)
		if len(d.confirms) == 0 {
			return false
		}
		yes := d.confirms[0]
		d.confirms = d.confirms[1:]
		return yes
	}
	tl.notify = func(text string, bad bool) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.told = append(d.told, text)
	}
	return d
}

// seen returns how many questions, pickers and messages the player has seen.
func (d *dialogs) seen() (asked, picked, told int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.asked), len(d.titles), len(d.told)
}

func (d *dialogs) lastTold() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.told) == 0 {
		return ""
	}
	return d.told[len(d.told)-1]
}

// copyOf makes a copy of Black Ops II in dir, as gameIn and hasT6 know one.
func copyOf(t *testing.T, dir string) string {
	t.Helper()
	write(t, filepath.Join(dir, "zone", "all", "patch_zm.ff"), "the patch")
	write(t, filepath.Join(dir, "binkw32.dll"), "bink")
	return dir
}

// configOf returns the config as the launcher's file has it.
func configOf(tl *testLauncher) config {
	tl.cfgLock.Lock()
	defer tl.cfgLock.Unlock()
	return tl.readConfig()
}

// downloading is a server that sends game files, and has a game in room ABCD. The game has an ID only where a test
// says so: a run doesn't start the player's game again into the game it left (play).
func downloading(t *testing.T, id string) *fakeServer {
	l := newFakeServer(t)
	l.files = map[string]string{"binkw32.dll": "bink", "zone/all/patch_zm.ff": "the patch", "zone/all/zm_tomb.ff": "Origins"}
	l.play = launcherapi.Play{Player: "Ann", Downloads: true, Room: "ABCD",
		Game: &launcherapi.Game{ID: id, Port: l.port(), Password: "pw", Name: "Ann"}}
	return l
}

// A folder that the player chose has the game in it, or in the places where a Steam library has it.
func TestGameIn(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "SteamLibrary")
	game := copyOf(t, filepath.Join(library, "steamapps", "common", titleT6.folder))
	games := filepath.Join(root, "Games")
	copied := copyOf(t, filepath.Join(games, titleT6.folder))
	downloaded := copyOf(t, filepath.Join(root, "Downloaded"))
	write(t, filepath.Join(downloaded, syncFile), "{}")
	for dir, want := range map[string]string{
		game:                                game,
		library:                             game,
		filepath.Join(library, "steamapps"): game,
		filepath.Join(library, "steamapps", "common"): game,
		games:                       copied,
		copied:                      copied,
		root:                        "",
		filepath.Join(game, "zone"): "",
		downloaded:                  "", // the launcher's own download is no copy of the player's
		"":                          "",
	} {
		if got := gameIn(titleT6, dir); got != want {
			t.Errorf("gameIn(%q) = %q, not %q", dir, got, want)
		}
	}
}

// On a PC where the launcher finds the game, as Steam installed it, the launcher asks nothing, shows no picker and no
// message: its run is as it was. The tray's menu says which folder the game starts from, and does nothing until the
// player clicks one of its items. Its first line has the launcher's version.
func TestFoundCopyAsksNothing(t *testing.T) {
	l := downloading(t, "one") // a game with an ID: the launcher starts the player's game into it once, and not again
	own := copyOf(t, filepath.Join(t.TempDir(), "SteamLibrary", "steamapps", "common", titleT6.folder))
	tl := newTestLauncher(t, "")
	tl.version = 4
	d := answer(tl, true)
	tl.copies = func(*title) []string { return []string{own} }
	g, menu, quit := stayWithTray(t, tl, l.link(), false)
	eventually(t, "the game started", func() bool { return g.count() == 1 })
	if line := g.line(0); !strings.Contains(line, `t6zm "`+own+`" -lan`) {
		t.Errorf("the game started with %s", line)
	}
	items := menu()
	texts := make([]string, len(items))
	for i, it := range items {
		texts[i] = it.text
	}
	if !slices.Contains(texts, "Black Ops II: your copy, "+short(own)) || !slices.Contains(texts, "Choose Black Ops II folder…") ||
		slices.ContainsFunc(texts, func(s string) bool { return strings.HasPrefix(s, "Delete") }) {
		t.Errorf("the menu: %q", texts)
	}
	if !strings.HasPrefix(texts[0], "Zombies Launcher v4: ") {
		t.Errorf("the menu's first line: %q", texts[0])
	}
	if asked, picked, told := d.seen(); asked+picked+told != 0 {
		t.Errorf("on a PC with the game, the launcher asked %d questions, showed %d pickers and %d messages: %q %q",
			asked, picked, told, d.asked, d.told)
	}
	if isFile(filepath.Join(tl.home, "t6", "binkw32.dll")) {
		t.Error("the launcher downloaded game files for a PC with the game")
	}
	quit()
}

// On a PC where the launcher finds no copy of the game, it asks nothing, downloads nothing and starts nothing: it tells
// the server that the PC has none, and that it has seen to what it can, and the room offers the download. The player
// shows it their copy in the tray's menu instead: the launcher looks again at once, tells the server which maps the
// folder has, and the game starts from it. A folder above the game's own, as a Steam library has it, is as good.
func TestNoGameUntilChosen(t *testing.T) {
	l := downloading(t, "")
	library := filepath.Join(t.TempDir(), "SteamLibrary")
	own := copyOf(t, filepath.Join(library, "steamapps", "common", titleT6.folder))
	write(t, filepath.Join(own, "zone", "all", "zm_tomb.ff"), "Origins")
	l.play.Zones = []string{"zone/all/zm_tomb.ff"}
	tl := newTestLauncher(t, "")
	d := answer(tl, true)
	g, menu, quit := stayWithTray(t, tl, l.link(), true)
	defer quit()
	eventually(t, "the launcher said that the PC has no copy of the game, and is ready as far as it goes", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		n := len(l.nones)
		return n > 0 && l.nones[n-1] && l.ready[n-1] && l.has[n-1] == "-"
	})
	time.Sleep(50 * time.Millisecond)
	if n, picked, told := d.seen(); n+picked+told != 0 || g.count() != 0 || isFile(filepath.Join(tl.home, "t6", "binkw32.dll")) {
		t.Fatalf("on a PC without the game: %d questions, %d folders, %d messages, %d games started, or a download",
			n, picked, told, g.count())
	}
	d.mu.Lock()
	d.picks = []string{library}
	d.mu.Unlock()
	item(t, menu, "Choose Black Ops II folder…").do()
	eventually(t, "the game started from the copy that the player chose", func() bool { return g.count() == 1 })
	if line := g.line(0); !strings.Contains(line, `t6zm "`+own+`" -lan`) {
		t.Errorf("the game started with %s", line)
	}
	// the launcher tells the server beside starting the game, so the server may hear of it after the game started
	eventually(t, "the launcher said that the PC has the game, with the map", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		n := len(l.nones)
		return !l.nones[n-1] && l.has[n-1] == "zone/all/zm_tomb.ff"
	})
	if c := configOf(tl); c.T6 != own || isFile(filepath.Join(tl.home, "t6", "binkw32.dll")) {
		t.Errorf("the config has %+v, or the launcher downloaded the game files", c)
	}
}

// A folder without the game, or with a path the game can't read, gets one message in the menu's "Choose Black Ops II
// folder…" that says what the folder needs, and the player chooses again, or cancels. Cancelling changes nothing.
func TestChooseWrongFolder(t *testing.T) {
	root := t.TempDir()
	wrong := filepath.Join(root, "Documents")
	write(t, filepath.Join(wrong, "notes.txt"), "notes")
	zoe := copyOf(t, filepath.Join(root, "Zoë", titleT6.folder))
	own := copyOf(t, filepath.Join(root, "Games", titleT6.folder))
	tl := newTestLauncher(t, "")
	d := answer(tl, true)
	d.choices, d.picks = []int{-1}, []string{wrong}
	tl.chooseFolder(titleT6)
	if len(d.asked) != 1 || !strings.HasPrefix(d.asked[0], "Black Ops II isn't in that folder.\n\n"+wrong) ||
		!strings.Contains(d.asked[0], "t6zm.exe") || !slices.Equal(d.answers[0], []string{"Choose another folder…"}) {
		t.Errorf("a wrong folder: asked %q, %q", d.asked, d.answers)
	}
	if _, err := os.Stat(tl.configFile()); err == nil {
		if c := configOf(tl); c.T6 != "" || c.T6Files != "" {
			t.Errorf("a wrong folder, then Cancel: the config has %+v", c)
		}
	}
	// a folder whose path the game can't read, then a wrong one, then the game's
	d.asked, d.answers = nil, nil
	d.choices, d.picks = []int{0, 0}, []string{zoe, wrong, own}
	tl.chooseFolder(titleT6)
	if len(d.asked) != 2 || !strings.Contains(d.asked[0], "can't run from that folder") || !strings.Contains(d.asked[0], "A to Z") ||
		!strings.Contains(d.asked[1], "isn't in that folder") || configOf(tl).T6 != own {
		t.Errorf("chose again: asked %q, config %+v", d.asked, configOf(tl))
	}
}

// lastNone reports whether the launcher last told the server that the PC has no copy of the game.
func (l *fakeServer) lastNone() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := len(l.nones)
	return n > 0 && l.nones[n-1]
}

// Where the server sends the game's files, the menu's "Choose Black Ops II folder…" offers to download the game to a
// folder without it: into a folder of its own, where the folder has other things. The launcher then downloads there,
// as at the page's Download button, and the game starts from there. The folder above it is as good a choice
// afterwards, and the player's own copy is still one click away.
func TestChooseFolderToDownloadTo(t *testing.T) {
	l := downloading(t, "")
	tl := newTestLauncher(t, "")
	d := answer(tl, true)
	g, menu, quit := stayWithTray(t, tl, l.link(), true)
	defer quit()
	eventually(t, "the launcher said that the PC has no copy of the game", l.lastNone)
	games := filepath.Join(t.TempDir(), "Games")
	write(t, filepath.Join(games, "notes.txt"), "notes")
	to := filepath.Join(games, titleT6.folder)
	d.mu.Lock()
	d.picks, d.choices = []string{games}, []int{1}
	d.mu.Unlock()
	item(t, menu, "Choose Black Ops II folder…").do()
	d.mu.Lock()
	if len(d.asked) != 1 || d.asked[0] != "Black Ops II isn't in that folder.\n\n"+games ||
		!slices.Equal(d.answers[0], []string{"Choose another folder…", "Download it there"}) ||
		!strings.Contains(d.titles[0], "or a folder to download the game to") {
		t.Errorf("a folder without the game: asked %q, %q, in a picker titled %q", d.asked, d.answers, d.titles)
	}
	d.mu.Unlock()
	if c := configOf(tl); c.T6 != "none" || c.T6Files != to {
		t.Fatalf("the config has %+v", c)
	}
	eventually(t, "the game started from the folder chosen, with the files downloaded there", func() bool {
		return g.count() == 1
	})
	if line := g.line(0); !strings.Contains(line, `t6zm "`+to+`" -lan`) ||
		read(t, filepath.Join(to, "binkw32.dll")) != "bink" || isFile(filepath.Join(tl.home, "t6", "binkw32.dll")) ||
		read(t, filepath.Join(games, "notes.txt")) != "notes" {
		t.Errorf("the game started with %s, or the files are not in the folder chosen alone", line)
	}
	if line := item(t, menu, "Black Ops II: ").text; !strings.HasPrefix(line, "Black Ops II: downloaded, ") ||
		!hasItem(menu, "Delete downloaded Black Ops II files") {
		t.Errorf("after the download, the menu says %q, or offers no delete", line)
	}
	// the folder above, again: the launcher knows its download there, and asks nothing
	own := copyOf(t, filepath.Join(t.TempDir(), "Mine"))
	d.mu.Lock()
	d.picks = []string{games, own, to}
	d.mu.Unlock()
	choose := item(t, menu, "Choose Black Ops II folder…")
	choose.do()
	if c := configOf(tl); c.T6 != "none" || c.T6Files != to {
		t.Errorf("the folder above the download, chosen again: the config has %+v", c)
	}
	// the player's own copy, and back to the download
	choose.do()
	if c := configOf(tl); c.T6 != own || c.T6Files != to {
		t.Errorf("the player's own copy, chosen: the config has %+v", c)
	}
	choose.do()
	if c := configOf(tl); c.T6 != "none" || c.T6Files != to {
		t.Errorf("the download, chosen again: the config has %+v", c)
	}
	if asked, _, _ := d.seen(); asked != 1 {
		t.Errorf("the launcher asked %d questions: %q", asked, d.asked)
	}
}

// The launcher moves no game files. While it has files that it downloaded, the menu takes no folder without the
// game, and offers no download to one. A folder that the player moved is one the launcher knows by its record
// there: the next run starts the game from it, and downloads nothing. A copy of the folder is as good.
func TestMovedDownloadIsChosen(t *testing.T) {
	l := downloading(t, "")
	tl := newTestLauncher(t, "")
	d := answer(tl, true)
	files := filepath.Join(tl.home, "t6")
	if code := tl.run(context.Background(), []string{l.download()}); code != 0 || len(tl.started) != 1 {
		t.Fatalf("Download: %d, started %+v\n%s", code, tl.started, tl.out)
	}
	empty := filepath.Join(t.TempDir(), "Empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	d.picks, d.choices = []string{empty}, []int{-1}
	tl.chooseFolder(titleT6)
	if len(d.asked) != 1 || !strings.HasPrefix(d.asked[0], "Black Ops II isn't in that folder.\n\n"+empty) ||
		!slices.Equal(d.answers[0], []string{"Choose another folder…"}) {
		t.Errorf("a folder without the game, with files downloaded elsewhere: asked %q, %q", d.asked, d.answers)
	}
	if c := configOf(tl); c.T6 != "" || c.T6Files != "" || !isFile(filepath.Join(files, "binkw32.dll")) {
		t.Fatalf("after Cancel, the config has %+v, or the files downloaded went", c)
	}
	// the player moves the folder, and chooses it where it is now
	moved := filepath.Join(t.TempDir(), "Games", "BO2")
	if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(files, moved); err != nil {
		t.Fatal(err)
	}
	d.asked, d.answers, d.told = nil, nil, nil
	d.picks = []string{moved}
	tl.chooseFolder(titleT6)
	if c := configOf(tl); c.T6 != "none" || c.T6Files != moved || len(d.asked)+len(d.told) != 0 {
		t.Fatalf("the folder moved, chosen: the config has %+v; asked %q, told %q", c, d.asked, d.told)
	}
	tl.again("")
	if code := tl.run(context.Background(), []string{l.link()}); code != 0 || len(tl.started) != 1 ||
		!strings.Contains(tl.started[0].line, `t6zm "`+moved+`" -lan`) || strings.Contains(tl.out.String(), "Downloading") ||
		isFile(filepath.Join(files, "binkw32.dll")) {
		t.Errorf("the next run, from the folder moved: %d, %+v\n%s", code, tl.started, tl.out)
	}
	// a copy of the folder: the launcher goes over to it, and leaves the other as it is
	copied := filepath.Join(t.TempDir(), "Copy")
	if err := os.CopyFS(copied, os.DirFS(moved)); err != nil {
		t.Fatal(err)
	}
	d.picks = []string{copied}
	tl.chooseFolder(titleT6)
	if c := configOf(tl); c.T6Files != copied || len(d.told) != 0 || !isFile(filepath.Join(moved, "binkw32.dll")) {
		t.Errorf("a copy of the folder, chosen: the config has %+v, the menu said %q, or the launcher deleted files", c,
			d.told)
	}
	// the launcher's own folder, chosen once the files are back there: the config names no folder for it
	if err := os.Rename(copied, files); err != nil {
		t.Fatal(err)
	}
	d.picks = []string{files}
	tl.chooseFolder(titleT6)
	if c := configOf(tl); c.T6 != "none" || c.T6Files != "" {
		t.Errorf("the launcher's own folder, chosen: the config has %+v", c)
	}
	// the other game's download is not this game's
	d.asked, d.answers = nil, nil
	d.picks, d.choices = []string{files}, []int{-1}
	tl.chooseFolder(titleT7)
	if c := configOf(tl); len(d.asked) != 1 || !strings.HasPrefix(d.asked[0], "Black Ops III isn't in that folder.") ||
		c.T7 != "" || c.T7Files != "" {
		t.Errorf("Black Ops II's download, chosen for Black Ops III: asked %q, config %+v", d.asked, c)
	}
}

// A first download that the drive has no room for fails with what the game needs and what the drive has, and what
// gets the game all the same. The player chooses another folder in the menu, and has the launcher download there:
// it does at once, and the game starts from that folder. The folder without room keeps nothing of the launcher's. A
// later download that the drive has no room for says only what it needs.
func TestNoRoomForTheDownload(t *testing.T) {
	l := downloading(t, "")
	tl := newTestLauncher(t, "")
	d := answer(tl, true)
	small := filepath.Join(tl.home, "t6")
	tl.free = func(dir string) (uint64, bool) {
		if samePath(dir, small) {
			return 3, true
		}
		return 1 << 40, true
	}
	g, menu, quit := stayWithTray(t, tl, l.download(), true)
	defer quit()
	failed := func() string {
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, r := range l.reports {
			if r.Failed != "" {
				return r.Failed
			}
		}
		return ""
	}
	eventually(t, "the player's page heard that the drive has no room", func() bool { return failed() != "" })
	if said := failed(); !strings.HasPrefix(said, "Black Ops II needs ") ||
		!strings.Contains(said, ", and the drive has ") ||
		!strings.HasSuffix(said, " free. Free some space, or choose another folder in the launcher's menu.") {
		t.Errorf("the launcher said %q", said)
	}
	if g.count() != 0 || isFile(filepath.Join(small, "binkw32.dll")) || hasItem(menu, "Delete downloaded") {
		t.Fatal("the launcher downloaded to a drive without room, or started a game, or the menu offers files to delete")
	}
	big := filepath.Join(t.TempDir(), "Big", "Black Ops II") // not there yet
	d.mu.Lock()
	d.picks, d.choices = []string{big}, []int{1}
	d.mu.Unlock()
	item(t, menu, "Choose Black Ops II folder…").do()
	if c := configOf(tl); c.T6 != "none" || c.T6Files != big {
		t.Fatalf("the config has %+v; asked %q", c, d.asked)
	}
	if _, err := os.Stat(small); err == nil {
		t.Error("the folder without room still has the record of a download that got nothing")
	}
	eventually(t, "the game started from the folder chosen", func() bool { return g.count() == 1 })
	if line := g.line(0); !strings.Contains(line, `t6zm "`+big+`" -lan`) ||
		read(t, filepath.Join(big, "binkw32.dll")) != "bink" {
		t.Errorf("the game started with %s", line)
	}
	later := &syncer{of: titleT7, need: 7e9, state: syncState{Files: map[string]syncHas{"zone/zm_common.ff": {}}}}
	if said := later.noRoom(3e9).Error(); said != "Black Ops III needs 7.0 GB more, and the drive has 3.0 GB free." {
		t.Errorf("a later download without room: the launcher said %q", said)
	}
}

// The page's Download button has the launcher download the game files into its own folder, and asks nothing. Any
// other link downloads none: a run that ends with nothing to play says why. The next run plays from the files that
// the launcher downloaded, and downloads nothing more. A server that sends no game files has the launcher say where
// the game is to come from.
func TestDownloadAtItsButton(t *testing.T) {
	l := downloading(t, "")
	tl := newTestLauncher(t, "")
	d := answer(tl, true)
	files := filepath.Join(tl.home, "t6")
	if code := tl.run(context.Background(), []string{l.link()}); code == 0 || len(tl.started) != 0 ||
		isFile(filepath.Join(files, "binkw32.dll")) || !strings.Contains(tl.out.String(),
		"Couldn't find Black Ops II on this PC. The page's Download button gets its game files.") {
		t.Fatalf("no Download: %d, started %+v\n%s", code, tl.started, tl.out)
	}
	tl.again("")
	if code := tl.run(context.Background(), []string{l.download()}); code != 0 || len(tl.started) != 1 ||
		!strings.Contains(tl.started[0].line, `t6zm "`+files+`" -lan`) || read(t, filepath.Join(files, "zone", "all", "zm_tomb.ff")) != "Origins" {
		t.Fatalf("Download: %d, started %+v\n%s", code, tl.started, tl.out)
	}
	tl.again("")
	if code := tl.run(context.Background(), []string{l.link()}); code != 0 || len(tl.started) != 1 ||
		strings.Contains(tl.out.String(), "Downloading") {
		t.Errorf("Download, then the next run: %d\n%s", code, tl.out)
	}
	// the run that ended said why in a message too, as it has no page to say it on (link)
	if n, picked, told := d.seen(); n+picked != 0 || told != 1 || !strings.HasPrefix(d.lastTold(), "Couldn't find") {
		t.Errorf("the launcher asked %d questions, showed %d folder pickers and %d messages: %q", n, picked, told, d.told)
	}
	// a server that sends no game files
	l.mu.Lock()
	l.play.Downloads = false
	l.mu.Unlock()
	tl = newTestLauncher(t, "")
	answer(tl, true)
	if code := tl.run(context.Background(), []string{l.download()}); code == 0 || len(tl.started) != 0 || !strings.Contains(tl.out.String(),
		"Couldn't find Black Ops II on this PC. Install it with Steam, or choose its folder in the launcher's menu.") {
		t.Errorf("a server that sends no files: %d, started %+v\n%s", code, tl.started, tl.out)
	}
}

// A change of the config from the tray's menu stays: a later change by the run, made from what it read before, keeps
// it, and the run's next search for the game files finds it.
func TestConfigChangesKeepEachOther(t *testing.T) {
	tl := newTestLauncher(t, "")
	if err := tl.change(func(c *config) { c.Servers = []string{"https://one.example"} }); err != nil {
		t.Fatal(err)
	}
	tl.loadConfig() // the run read the config
	own := copyOf(t, filepath.Join(t.TempDir(), "Mine"))
	if _, err := tl.rewrite(func(c *config) { c.T6 = own }); err != nil { // the menu changed it since
		t.Fatal(err)
	}
	if tl.cfg.T6 != "" {
		t.Fatal("the menu's change went into the run's copy of the config")
	}
	if err := tl.change(func(c *config) { c.Servers = append(c.Servers, "https://two.example") }); err != nil {
		t.Fatal(err)
	}
	if c := configOf(tl); c.T6 != own || !slices.Equal(c.Servers, []string{"https://one.example", "https://two.example"}) {
		t.Errorf("after both changes, the config has %+v", c)
	}
}

// The menu's "Choose Black Ops II folder…" points the launcher at the player's copy while the game runs. The game
// that runs goes on, the room's next game starts from the folder chosen, and so does the next run. The game files
// that the launcher downloaded stay.
func TestMenuChoosesTheFolder(t *testing.T) {
	l := downloading(t, "one")
	l.play.Plutonium = 1 // the revision of the tests' updater: a game that runs could join the next game, but for its folder
	tl := newTestLauncher(t, "")
	d := answer(tl, true)
	files := filepath.Join(tl.home, "t6")
	g, menu, quit := stayWithTray(t, tl, l.download(), true)
	eventually(t, "the game started from the files downloaded", func() bool { return g.count() == 1 })
	if line := g.line(0); !strings.Contains(line, `t6zm "`+files+`" -lan`) {
		t.Fatalf("the game started with %s", line)
	}
	own := copyOf(t, filepath.Join(t.TempDir(), "Games", titleT6.folder))
	d.mu.Lock()
	d.picks = []string{filepath.Dir(own)}
	d.mu.Unlock()
	item(t, menu, "Choose Black Ops II folder…").do()
	if told := d.lastTold(); !strings.Contains(told, "next time") || !strings.Contains(told, own) {
		t.Errorf("the menu said: %q", told)
	}
	if c := configOf(tl); c.T6 != own {
		t.Errorf("the config has %+v", c)
	}
	if !strings.HasPrefix(item(t, menu, "Black Ops II: ").text, "Black Ops II: your copy, ") || !hasItem(menu, "Delete downloaded Black Ops II files") ||
		read(t, filepath.Join(files, "binkw32.dll")) != "bink" {
		t.Error("the files downloaded went, or the menu doesn't say the folder chosen")
	}
	// the room's next game, which the game that runs would join, were it not for the folder chosen
	l.mu.Lock()
	l.play.Game = &launcherapi.Game{ID: "two", Port: l.port(), Password: "pw", Name: "Ann", Up: true}
	l.mu.Unlock()
	eventually(t, "the game started for the room's next game", func() bool { return g.count() == 2 })
	if line := g.line(1); !strings.Contains(line, `t6zm "`+own+`" -lan`) {
		t.Errorf("the room's next game started with %s", line)
	}
	g.mu.Lock()
	first := g.all[0]
	g.mu.Unlock()
	// it was told to quit, as the launcher closes a game on Plutonium, and nothing else
	if typed := first.typed(); len(typed) != 1 || typed[0] != quitLine || !first.stopped.Load() {
		t.Errorf("the game from the files downloaded was told %q, or not closed", typed)
	}
	// the player closes the game, and joins again: the run finds the game files anew
	g.stays.Store(false)
	g.closeAll()
	time.Sleep(100 * time.Millisecond) // many times what the launcher waits between two looks at the game
	tl.press()
	eventually(t, "the game started again as the player asked", func() bool { return g.count() == 3 })
	if line := g.line(2); !strings.Contains(line, `t6zm "`+own+`" -lan`) {
		t.Errorf("the next run started the game with %s", line)
	}
	if asked, picked, _ := d.seen(); asked != 0 || picked != 1 {
		t.Errorf("asked %d questions and showed %d pickers: %q", asked, picked, d.asked)
	}
	quit()
}

// The menu's "Delete downloaded Black Ops II files…" deletes nothing while the game runs. Once the game is closed,
// it asks, and deletes them; the menu then offers nothing to delete.
func TestMenuDeletesTheDownload(t *testing.T) {
	l := downloading(t, "one")
	tl := newTestLauncher(t, "")
	d := answer(tl, true)
	files := filepath.Join(tl.home, "t6")
	g, menu, quit := stayWithTray(t, tl, l.download(), true)
	eventually(t, "the game started", func() bool { return g.count() == 1 })
	d.mu.Lock()
	d.confirms = []bool{true, true}
	d.mu.Unlock()
	del := item(t, menu, "Delete downloaded Black Ops II files (")
	del.do()
	if told := d.lastTold(); !strings.HasPrefix(told, "Close Black Ops II first") {
		t.Errorf("with the game running, the menu said %q", told)
	}
	if asked, _, _ := d.seen(); asked != 0 || read(t, filepath.Join(files, "binkw32.dll")) != "bink" {
		t.Fatalf("with the game running, the menu asked %q, or deleted files", d.asked)
	}
	g.stays.Store(false)
	g.closeAll()
	del.do()
	if asked, _, _ := d.seen(); asked != 1 || !strings.Contains(d.asked[0], "Delete the downloaded Black Ops II files") ||
		!strings.Contains(d.asked[0], files) || !strings.Contains(d.asked[0], "Download button gets them again") {
		t.Errorf("with the game closed, the menu asked %q", d.asked)
	}
	if _, err := os.Stat(files); err == nil || !strings.Contains(d.lastTold(), "Deleted") {
		t.Errorf("the files downloaded are still there, or the menu said %q", d.lastTold())
	}
	if hasItem(menu, "Delete downloaded Black Ops II files") || item(t, menu, "Black Ops II: ").text != "Black Ops II: no game files yet" {
		t.Error("the menu still has the files downloaded")
	}
	quit()
}

// Game files that the menu deleted while the launcher waited for the room's game start no game: the launcher tells
// the player's page why.
func TestMenuDeletesWhileTheLauncherWaits(t *testing.T) {
	l := downloading(t, "")
	l.play.Game = nil // the room's game is not up yet
	tl := newTestLauncher(t, "")
	d := answer(tl, true)
	g, menu, quit := stayWithTray(t, tl, l.download(), false)
	eventually(t, "the PC is ready, with the files downloaded", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.ready) > 0 && l.ready[len(l.ready)-1]
	})
	d.mu.Lock()
	d.confirms = []bool{true}
	d.mu.Unlock()
	item(t, menu, "Delete downloaded Black Ops II files (").do()
	if told := d.lastTold(); !strings.Contains(told, "Deleted") {
		t.Fatalf("the menu said %q", told)
	}
	l.mu.Lock()
	l.play.Game = &launcherapi.Game{Port: l.port(), Password: "pw", Name: "Ann"}
	l.mu.Unlock()
	eventually(t, "the player's page heard why no game started", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return slices.ContainsFunc(l.reports, func(r launcherapi.Report) bool { return strings.Contains(r.Failed, "were deleted") })
	})
	if n := g.count(); n != 0 {
		t.Errorf("the launcher started %d games from the files deleted", n)
	}
	quit()
}

// games is what a launcher that stays started: each game's command line. Its games stay open while stays is set, as
// a player's does; else they close as they start.
type games struct {
	mu    sync.Mutex
	lines []string
	all   []*fakeGame
	stays atomic.Bool
}

func (g *games) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.lines)
}

func (g *games) line(i int) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lines[i]
}

func (g *games) closeAll() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, game := range g.all {
		game.open.Store(false)
	}
}

// The menu goes to the server's page, and opens the folder that the launcher is installed in. It opens Plutonium's
// too, and the one that BOIII keeps its data in, once the PC has each: a PC that has played Black Ops III alone has
// no Plutonium, and one that has not played it has nothing of BOIII's.
func TestMenuOpensTheFolders(t *testing.T) {
	tl := newTestLauncher(t, "")
	tl.boiiiData = filepath.Join(filepath.Dir(tl.home), "boiii")
	var opened []string
	tl.browse = func(dir string) { opened = append(opened, dir) }
	menu := tl.menu("zombies.example.com", func() {})
	if !hasItem(menu, "Go to the page") || hasItem(menu, "Open Plutonium folder") || hasItem(menu, "Open BOIII folder") {
		t.Errorf("the menu of a PC that has played nothing has no way to the page, or opens a folder that isn't there")
	}
	item(t, menu, "Open launcher folder").do()
	for _, dir := range []string{tl.plutonium, tl.boiiiData} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	item(t, menu, "Open Plutonium folder").do()
	item(t, menu, "Open BOIII folder").do()
	if !slices.Equal(opened, []string{tl.home, tl.plutonium, tl.boiiiData}) {
		t.Errorf("the menu opened %q, not the launcher's folder, Plutonium's and then BOIII's", opened)
	}
	if items := menu(); len(items) < 2 || items[len(items)-1].text != "Quit" || items[len(items)-2].text != "" {
		t.Errorf("the menu doesn't end with Quit, in a group of its own")
	}
}

// stayWithTray runs tl as a launcher that stays, with a tray whose menu the test opens with menu. Its games stay open
// as they start when stays is set. quit ends it.
func stayWithTray(t *testing.T, tl *testLauncher, link string, stays bool) (g *games, menu func() []menuItem, quit func()) {
	t.Helper()
	g = &games{}
	g.stays.Store(stays)
	tl.start = func(exe, line, dir string) (game, error) {
		fg := &fakeGame{}
		fg.open.Store(g.stays.Load())
		g.mu.Lock()
		g.lines, g.all = append(g.lines, line), append(g.all, fg)
		g.mu.Unlock()
		return fg, nil
	}
	var mu sync.Mutex
	var shown func() []menuItem
	tl.tray = func(host string, m func() []menuItem) func() {
		mu.Lock()
		shown = m
		mu.Unlock()
		return func() {}
	}
	tl.stays = true
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- tl.run(ctx, []string{link}) }()
	menu = func() []menuItem {
		eventually(t, "the tray's icon is there", func() bool { mu.Lock(); defer mu.Unlock(); return shown != nil })
		mu.Lock()
		defer mu.Unlock()
		return shown()
	}
	return g, menu, func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the launcher did not end as it was quit")
		}
	}
}

// item returns the menu's item whose text begins with text.
func item(t *testing.T, menu func() []menuItem, text string) menuItem {
	t.Helper()
	for _, it := range menu() {
		if strings.HasPrefix(it.text, text) {
			return it
		}
	}
	t.Fatalf("the menu has no %q", text)
	return menuItem{}
}

func hasItem(menu func() []menuItem, text string) bool {
	return slices.ContainsFunc(menu(), func(it menuItem) bool { return strings.HasPrefix(it.text, text) })
}
