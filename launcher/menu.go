package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// The launcher's icon in the tray has a menu (serve), which the tray shows when the player clicks the icon. Its first
// line names the launcher, with its version (versionName), and the server. Besides going to the server's page ("Go
// to the page") and quitting, the menu is where the player sees and changes the game files that the launcher uses. A
// greyed line says which folder a game starts from. "Choose Black Ops II folder…" is the one item for the game's
// folder, in Windows' folder picker (pickGame): it points the launcher at the player's own copy, at the game files
// that the launcher downloaded, where the player moved them, or at a folder to download the game to. "Delete
// downloaded Black Ops II files…" deletes the files that the launcher downloaded, as uninstalling does. Nothing of
// this runs until the player clicks an item, so a PC where the launcher finds the game sees nothing new.
//
// "Open launcher folder", "Open Plutonium folder" and "Open BOIII folder" show the player a folder each (browse):
// the launcher's, which has its log and its config, Plutonium's, and the one that BOIII keeps its data in
// (boiiiData). BOIII's program is in the launcher's folder. The last two are in the menu once the PC has the folder.
//
// Each line of a group names its game. The launcher starts three (title.go), and keeps each one's folders under that
// game's names in the config (config.own, config.files). The menu has the group of the game that the launcher is at,
// and of a game that the PC has a copy or downloaded files of: a player of one game sees nothing of the others.
//
// The groups are in the menu of a launcher with no window (boxes), which is what a link starts. A launcher in a
// terminal asks there for folders. The items that open a folder come after the groups, in every launcher's menu.
// The menu runs beside the run, on goroutines of its own. It changes the config only
// with rewrite (config.go), and it shares with the run what gameState has, under stateLock.

// menuItem is a line of the tray icon's menu. A line with no text is a separator. A line with no do is greyed: it
// only says something.
type menuItem struct {
	text string
	do   func()
}

// gameState is what the run and the tray's menu know of a title's game files.
type gameState struct {
	known bool   // the run, or a look at the PC, set dir
	dir   string // the folder that the game starts from, or "" when the launcher has none yet
	own   bool   // dir is the player's own copy, not the game files the launcher downloaded
	// chosen marks a dir that the player chose in the menu, or a dir that the menu left the game without (""), since
	// the run last found the game files. The game's next start uses it (startFrom). lost says why the game has no
	// folder then, for the player's page.
	chosen bool
	lost   string
	files  string // the folder of the game files that the launcher downloaded, or "" when it has none
	bytes  int64  // their size
	// to is the folder that the player named for the game files that the launcher downloads (config.files), or ""
	// when they go into the launcher's own folder.
	to   string
	game game // the game that the launcher started last
	// getting is set while the run finds the game files, which may take a download.
	getting bool
	// sends is set when the server of the run sends the title's game files (launcherapi.Title: Downloads). The menu
	// then takes a folder without the game as one to download it to (pickGame). get is set when the player asked
	// for that download there, until the next run takes it (takeDownload).
	sends, get bool
}

// share runs f on what the run and the menu know of the game files of the title t.
func (la *launcher) share(t *title, f func(s *gameState)) {
	la.stateLock.Lock()
	defer la.stateLock.Unlock()
	if la.states == nil {
		la.states = map[string]*gameState{}
	}
	s := la.states[t.id]
	if s == nil {
		s = &gameState{}
		la.states[t.id] = s
	}
	f(s)
}

// menu returns what the tray's menu has, for a launcher that stays: open opens the server's page. The tray calls it
// each time the player opens the menu. It works out the menu from what the run and the menu last found, which it
// reads at once, so the menu opens without a wait.
func (la *launcher) menu(host string, open func()) func() []menuItem {
	if la.boxes {
		go la.look()
	}
	return func() []menuItem {
		items := []menuItem{{text: appName + " " + la.versionName() + ": " + host}, {}, {text: "Go to the page", do: open}, {}}
		if la.boxes {
			at := la.title()
			for _, t := range titles {
				var s gameState
				la.share(t, func(now *gameState) { s = *now })
				if t != at && s.dir == "" && s.files == "" {
					continue // a game that the player doesn't play here, and that the PC has nothing of
				}
				items = append(items, menuItem{text: s.line(t)},
					menuItem{text: "Choose " + t.name + " folder…", do: func() { la.chooseFolder(t) }})
				if s.files != "" {
					items = append(items, menuItem{text: fmt.Sprintf("Delete downloaded %s files (%s)…", t.name, megabytes(s.bytes)),
						do: func() { la.deleteFiles(t) }})
				}
				items = append(items, menuItem{})
			}
		}
		items = append(items, menuItem{text: "Open launcher folder", do: func() { la.browse(la.home) }})
		for _, f := range []struct{ name, dir string }{{"Plutonium", la.plutonium}, {"BOIII", la.boiiiData}} {
			if isDir(f.dir) { // a PC that has played Black Ops III alone has no Plutonium, and the other way around
				items = append(items, menuItem{text: "Open " + f.name + " folder", do: func() { la.browse(f.dir) }})
			}
		}
		return append(items, menuItem{}, menuItem{text: "Quit", do: la.quit})
	}
}

// line is the menu's line that says which game files the title t starts from.
func (s gameState) line(t *title) string {
	switch {
	case s.dir != "" && s.own:
		return t.name + ": your copy, " + short(s.dir)
	case s.dir != "":
		return fmt.Sprintf("%s: downloaded, %s, %s", t.name, megabytes(s.bytes), short(s.dir))
	case s.to != "":
		return t.name + ": no game files yet, downloads to " + short(s.to)
	}
	return t.name + ": no game files yet"
}

// short returns a folder's path for a line of the menu: whole, or without its middle when it is long.
func short(path string) string {
	r := []rune(path)
	if len(r) <= 60 {
		return path
	}
	return string(r[:20]) + "…" + string(r[len(r)-39:])
}

// look finds each title's game files as a run does (gameFiles), but changes nothing and asks nothing. It is for the
// menu to show before the run has found them.
func (la *launcher) look() {
	la.cfgLock.Lock()
	c := la.readConfig()
	la.cfgLock.Unlock()
	for _, t := range titles {
		dir, files := c.ownCopy(t, la.copies), c.downloads(t, la.home)
		_, bytes, ok := synced(files)
		if dir == "" && ok && t.has(files) {
			dir = files
		}
		la.share(t, func(s *gameState) {
			if !s.known {
				s.known, s.dir, s.own, s.to = true, dir, dir != files, *c.files(t)
				s.files, s.bytes = "", 0
				if ok && bytes > 0 { // a record of no file is of a download that got nothing, as one without room
					s.files, s.bytes = files, bytes
				}
			}
		})
	}
}

// finding and found mark the run's search for the game files of its title (gameFiles), for the menu. sends says
// whether the run's server sends the title's game files. found records the folder that the game starts from, dir, or
// "" when the run found none, and what the launcher has downloaded. A folder that the player chose in the menu
// meanwhile stays the one the game's next start uses.
func (la *launcher) finding(sends bool) {
	la.share(la.title(), func(s *gameState) { s.getting, s.chosen, s.lost, s.sends = true, false, "", sends })
}

func (la *launcher) found(dir string) {
	t := la.title()
	files, to := la.downloads(), *la.cfg.files(t)
	_, bytes, ok := synced(files)
	la.share(t, func(s *gameState) {
		s.getting, s.known = false, true
		if !s.chosen {
			s.dir, s.own, s.to = dir, dir != files, to
		}
		s.files, s.bytes = "", 0
		if ok && bytes > 0 {
			s.files, s.bytes = files, bytes
		}
	})
}

// startFrom returns the folder that the game of the run's title starts from: dir, which the run found, or the folder
// that the player chose in the menu since. started records the game that the launcher started (launch).
func (la *launcher) startFrom(dir string) (string, error) {
	var chosen bool
	var now, lost string
	la.share(la.title(), func(s *gameState) { chosen, now, lost = s.chosen, s.dir, s.lost })
	switch {
	case !chosen:
		return dir, nil
	case now == "":
		return "", errors.New(lost)
	}
	return now, nil
}

func (la *launcher) started(g game) {
	la.share(la.title(), func(s *gameState) { s.game = g })
}

// running reports whether the game that the launcher started runs.
func (s gameState) running() bool { return s.game != nil && s.game.running() }

// menuTurn takes the turn of one of the menu's items, which shows dialogs. It returns false while another item has
// it: a second click does nothing then. menuDone gives it up.
func (la *launcher) menuTurn() (ok bool) {
	la.stateLock.Lock()
	defer la.stateLock.Unlock()
	ok, la.menuBusy = !la.menuBusy, true
	return ok
}

func (la *launcher) menuDone() {
	la.stateLock.Lock()
	defer la.stateLock.Unlock()
	la.menuBusy = false
}

// chooseFolder is the menu's "Choose Black Ops II folder…", for the title t. The player points the launcher at the
// game's folder, which the game starts from from its next start (pickGame): their own copy of the game, or the game
// files that the launcher downloaded, in the folder that the player moved them to, or a folder that the launcher is
// to download the game to now. With either of the last two, the launcher plays from the files that it downloads,
// whatever copy the PC has (the config's folder of their own copy is "none"), until the player chooses their copy
// again.
//
// The game files that the launcher downloaded stay where they are: the menu deletes them only when the player asks
// for that (deleteFiles), and the launcher moves none. A record that a download left in the folder before, of no
// file, goes: a first download that the drive had no room for leaves one (sync). The menu's line then names the
// folder, and the run looks at the game files again, so the player's page says what the PC has now. A run that the
// player asked a download of downloads, as one that the page's Download button started (takeDownload). That is all
// the launcher says of it, unless the game runs: the player then hears that the game that runs is not affected.
func (la *launcher) chooseFolder(t *title) {
	if !la.menuTurn() {
		return
	}
	defer la.menuDone()
	chose, err := la.pickGame(t)
	if err != nil {
		la.notify(sentence(err), true)
		return
	}
	if chose == (gameFolder{}) {
		return
	}
	var now gameState
	la.share(t, func(s *gameState) { now = *s })
	if chose.files != "" && now.getting {
		la.notify("The launcher is using the game files. Try again when it's done.", true) // a download may run
		return
	}
	before := ""
	c, err := la.rewrite(func(c *config) {
		before = c.downloads(t, la.home)
		if chose.own != "" {
			*c.own(t) = chose.own
			return
		}
		*c.own(t), *c.files(t) = "none", chose.files
		if samePath(chose.files, ownFolder(t, la.home)) {
			*c.files(t) = "" // the launcher's own folder, which the config names by naming none
		}
	})
	if err != nil {
		la.notify(fmt.Sprintf("Couldn't save the folder: %v", err), true)
		return
	}
	from := chose.own
	if chose.files != "" {
		from = chose.files
		if state, bytes, ok := synced(before); ok && bytes == 0 && !samePath(before, from) {
			if release, free := tryFilesTurn(); free { // no other launcher on the PC is at the folder
				unsync(before, state)
				if samePath(before, ownFolder(t, la.home)) {
					os.Remove(filepath.Dir(before)) // the folder the launcher made for them at a disk's root, if it made one
				}
				release()
			}
		}
	}
	_, bytes, ok := synced(from)
	has := chose.own != "" || ok && t.has(from)
	running := false
	la.share(t, func(s *gameState) {
		s.known, s.chosen, s.lost, s.dir, s.own, s.get = true, true, "", from, chose.own != "", chose.get
		if chose.files != "" {
			s.to, s.files, s.bytes = *c.files(t), "", 0
			if ok && bytes > 0 {
				s.files, s.bytes = from, bytes
			}
		}
		if !has {
			// the folder has no game yet, or not all of it: a download gets it
			s.dir, s.lost = "", t.name+" has another folder now, with no game in it yet. Try again from the page."
		}
		running = s.running()
	})
	select {
	case la.chosen <- struct{}{}: // the run looks again, and the page says what the PC has now
	default:
	}
	if running && has {
		la.notify(fmt.Sprintf("%s starts from here next time.\n\n%s", t.name, from), false)
	}
}

// takeDownload reports whether the player asked in the menu for the download of the title t, to a folder that they
// chose there (chooseFolder), since the last run. The run then downloads as one that the page's Download button
// started (gameFiles). A run at another title takes the request away all the same: no later run downloads for it.
func (la *launcher) takeDownload(t *title) (asked bool) {
	la.stateLock.Lock()
	defer la.stateLock.Unlock()
	for id, s := range la.states {
		asked = asked || s.get && id == t.id
		s.get = false
	}
	return asked
}

// deleteFiles is the menu's "Delete downloaded Black Ops II files…", for the title t. It deletes what the launcher
// downloaded, as uninstalling does (synced, unsync), once the player agrees. It deletes nothing while the game runs,
// or while a launcher gets game files.
func (la *launcher) deleteFiles(t *title) {
	if !la.menuTurn() {
		return
	}
	defer la.menuDone()
	la.cfgLock.Lock()
	c := la.readConfig()
	la.cfgLock.Unlock()
	files := c.downloads(t, la.home)
	state, bytes, ok := synced(files)
	if !ok {
		la.share(t, func(s *gameState) { s.files, s.bytes = "", 0 }) // gone already
		return
	}
	if why := la.notNow(t); why != "" {
		la.notify(why, true)
		return
	}
	var now gameState
	la.share(t, func(s *gameState) { now = *s })
	question := fmt.Sprintf("Delete the downloaded %s files (%s)?\n\n%s", t.name, megabytes(bytes), files)
	if now.dir == files {
		question += "\n\nThe game uses them now. The page's Download button gets them again."
	}
	if !la.confirm(question) {
		return
	}
	// Another launcher on the PC may be getting files into the folder: it has the turn then. The run of this one has
	// the turn while it finds the game files, too. The turn is given up before any message, which may stay open.
	release, ok := tryFilesTurn()
	if !ok {
		la.notify("Another user's launcher on this PC is using the game files. Try again when it's done.", true)
		return
	}
	why := la.notNow(t) // the run may have started on the game files while the player read the question
	left := 0
	if why == "" {
		left = unsync(files, state)
		if left == 0 && *c.files(t) == "" {
			os.Remove(filepath.Dir(files)) // the folder the launcher made for them at a disk's root, if it made one
		}
	}
	release()
	if why != "" {
		la.notify(why, true)
		return
	}
	_, bytesLeft, kept := synced(files)
	la.share(t, func(s *gameState) {
		s.files, s.bytes = "", 0
		if kept {
			s.files, s.bytes = files, bytesLeft
		}
		if !kept && s.dir == files {
			s.dir, s.chosen, s.lost = "", true, "The downloaded game files were deleted. Try again from the page."
		}
	})
	if left > 0 {
		la.notify(fmt.Sprintf("Couldn't delete some of the files (is the game open?).\n\n%s", files), true)
		return
	}
	la.notify(fmt.Sprintf("Deleted the downloaded files (%s).", megabytes(bytes)), false)
}

// notNow returns why the menu deletes no game files of the title t now, or "" when it may: it deletes none while the
// game runs, or while the run finds the game files.
func (la *launcher) notNow(t *title) string {
	var now gameState
	la.share(t, func(s *gameState) { now = *s })
	switch {
	case now.running():
		return "Close " + t.name + " first."
	case now.getting:
		return "The launcher is using the game files. Try again when it's done."
	}
	return ""
}
