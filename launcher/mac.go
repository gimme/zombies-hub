package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"zombies/internal/launcherapi"
)

// On a Mac the launcher runs in Wine, which the script mac.sh starts it in. The launcher updates itself there as it
// does on Windows (update.go), and it keeps the script up to date too. Each build has the script of its own release
// inside it (macScript), and a release that plays on a Mac puts that script in the place of the copy that the Mac's
// app runs (keepScript). The maker signs the build's hash, which covers the script, so the script is the maker's as
// surely as the build is. An update can't bring back an earlier build's script, as it can't bring back an earlier
// build. A signature of the script's own would add nothing to that. The line for Terminal that installs the launcher
// runs the script it fetches before anything could check one, just as the player on a PC runs the setup they
// downloaded. And a Mac has no command that the script could count on to check one.
//
// The run that puts a script in place was started by the copy before it. That copy's setup also brought
// plutonium-mac-aio, which has the Wine, to the commit that it names. So the script says which version it is, in the
// variable macEnv, as it starts the launcher. When the Mac's setup is behind the script it says a version below every
// launcher's macNeeds instead (mac.sh: aio_behind). A build of the launcher that needs a later script, or a setup
// that is behind, does not play. It ends, and the player's room shows the line for Terminal, which runs the latest
// script's setup (launcherapi.Report: Setup). A launcher that no script started, as on Windows, has no such variable.

// macEnv is the variable in which mac.sh gives the launcher the script's version (mac_version there).
const macEnv = "ZOMBIES_LAUNCHER_MAC"

// macNeeds is the lowest version of mac.sh that this build of the launcher plays with. Raise it to the script's
// mac_version only for a change to the script that the launcher or the game can't do without for one run. A build's
// first run on each Mac is under the script of the build before it, so a raise sends each Mac's player to Terminal
// once (above). A later commit of plutonium-mac-aio needs no raise: the script that names it tells that the Mac's
// setup is behind it. TestMacScript checks that the script is of that version at least. Version 2 is the first for
// Black Ops III: it sets what Wine's GStreamer module needs, for that game's videos (boiii_mac.go: haveVideos).
const macNeeds = 2

// macScript is mac.sh as this build's release has it (launcherapi.MacSetup), which the build puts in the place of the
// copy on a Mac (keepScript).
//
//go:embed mac.sh
var macScript []byte

// keepScript puts the script of this build's release (macScript) in the place of the copy in the launcher's folder
// on a Mac. That copy is the one the app that takes the launcher's links runs (mac.sh: keep_script, make_app). A run
// of a link calls keepScript once the launcher has taken any later release (update), so the build that plays is the
// one that brings the script to its own. The copy takes effect at the next link. Like update, keepScript acts only
// for a release that runs as the installed launcher on a Mac. A dev build (version 0) leaves the script that it was
// installed with (docs/development.md).
//
// keepScript leaves a copy that is the same, and one of a later version (scriptVersion). A later copy came from a
// later release through the line for Terminal, whose setup then couldn't download that release's launcher. This
// build takes that release in its own place as soon as it can.
//
// The copy is replaced as a whole: a new file is renamed to its name, and the old one is never written over. Bash
// reads a script as it runs it, and a copy that is running now goes on reading the old file.
func (la *launcher) keepScript() {
	if la.mac == "" || la.version <= 0 || la.exe == "" || !sameFile(la.exe, la.installed()) {
		return
	}
	file := filepath.Join(la.home, launcherapi.MacSetup)
	if have, err := os.ReadFile(file); err == nil &&
		(bytes.Equal(have, macScript) || scriptVersion(have) > scriptVersion(macScript)) {
		return
	}
	if err := writeFile(file, macScript); err != nil {
		la.say("This Mac's script for the launcher couldn't be brought up to date, and stays as it was: %v", err)
		return
	}
	la.say("This Mac's script for the launcher is now this release's.")
}

// scriptVersionLine is the line of a script for a Mac that says its version.
var scriptVersionLine = regexp.MustCompile(`(?m)^mac_version=([0-9]+)$`)

// scriptVersion returns the version of a script for a Mac (mac_version in mac.sh), or 0 for one that says none.
func scriptVersion(script []byte) int {
	m := scriptVersionLine.FindSubmatch(script)
	if m == nil {
		return 0
	}
	v, _ := strconv.Atoi(string(m[1]))
	return v
}

// errSetup is the error of a launcher that runs on a Mac through a script older than it needs (macNeeds), or through
// one whose setup is behind it.
var errSetup = errors.New("This Mac's Zombies Launcher needs an update: paste the line from the room's page into Terminal again.")

// macOld reports whether the launcher runs on a Mac through a script older than this build needs. mac is the
// script's version, as macEnv has it: 0 from a script whose setup is behind it, or "" where no script started the
// launcher.
func macOld(mac string) bool {
	if mac == "" {
		return false
	}
	v, err := strconv.Atoi(mac)
	return err != nil || v < macNeeds
}

// errScreens is the error of a launcher on a Mac whose Wine no longer knows the Mac's main screen as a game is to
// start (wineKnowsScreens). The run ends with againStatus for it, and reports no failure.
var errScreens = errors.New("Wine has lost this Mac's main screen, as it does when the main screen is connected or " +
	"disconnected while it runs. Wine starts again.")

// againStatus is the exit status of the launcher's program on a Mac whose Wine has lost the Mac's main screen: of
// the program that was only asked (screensArg), and of a launcher that ends for Wine to start anew. The script that
// runs a launcher there then stops Wine and runs the launcher again with the same link (mac.sh: cmd_link), and sets
// againEnv for it. No program ends with that status by itself, nor one that Windows ends. A script from before the
// launcher ended so only ends with it: the room's button then starts the launcher again, under the script that this
// build put in that one's place (keepScript).
const (
	againStatus = 75
	againEnv    = "ZOMBIES_LAUNCHER_AGAIN"
)

// restarting is what the room's button says while Wine starts anew: a launcher that stays reports it as it ends for
// that (serve), and the server has it until the launcher that the script runs next reports what it does. Without
// it, the button of a room whose game runs offered to join the game by hand for those seconds.
const restarting = "Restarting Wine"

// wineKnowsScreens returns errScreens for a launcher on a Mac whose Wine has lost the Mac's main screen (screens). A
// launcher calls it before it starts a game.
//
// plutonium-mac-aio's Wine notes the Mac's screens as it starts, and again as they change. When a screen is
// connected that is the main one at once, or the main one is disconnected, it is left with no main screen. Its
// primary monitor is then its stand-in for a PC with none (screensKnown), and Direct3D lists no output. Its first
// display has the place and the modes of the screen that is now beside the main one, and is not the primary one
// (after a main screen was connected), or still those of the screen that is gone (after the main one was
// disconnected). A program that starts in that Wine finds the same, for as long as the Wine runs, or until the
// screens are again as they were when it started. Black Ops II then ends as it starts, with "DirectX encountered an
// unrecoverable error". Seen on macOS 27 with the Wine of mac.sh's aio_commit, in December 2026, in a prefix of that
// Wine alone too.
//
// A Wine that starts reads the screens right. So the launcher ends, for the script to stop Wine and run the launcher
// again, which then starts the game. The launcher that the script ran so (anew) starts its first game whatever Wine
// says of the screens, and asks again from the game after that one, as a launcher stays for days. So no launcher
// ends for Wine to start anew before it has started a game in the Wine that started for it, also on a Mac whose
// Wine never knew the screens.
func (la *launcher) wineKnowsScreens() error {
	switch {
	case la.screens == nil:
	case la.anew:
		la.anew = false
	case !la.screens():
		return errScreens
	}
	return nil
}

// A launcher that stays may end for Wine to start anew at a press of its player's that asks for another game than
// its link did: for a room's game where the link asked to play alone, or for another title or map. The script runs
// the next launcher with the link that it has, which is the first one's. So the launcher that ends leaves what its
// run was for (leaveOff): the press, as the launcher of a press's link leaves it for the one that runs (notePress),
// and in a note of its own (againNote) whether the run was to play alone. The launcher that the script runs next
// starts with that (leftOff).

// againNote is the file of the note that says whether the run of a launcher that ended for Wine to start anew was
// to play alone: "true" or "false". It is in the launcher's folder, as the notes of the presses are (pressNote).
func againNote(home string, l link) string { return filepath.Join(home, "again-"+l.id()+".txt") }

// leaveOff notes what the run of a launcher that ends for Wine to start anew was for: to play alone or not (solo),
// and the title and the map that the player asked for (asked).
func leaveOff(home string, solo bool, asked link) {
	asked.solo = solo
	notePress(home, asked)
	os.WriteFile(againNote(home, asked), []byte(strconv.FormatBool(solo)), 0o644)
}

// leftOff returns what the launcher that ended for Wine to start anew left (leaveOff), for the launcher of the link
// l that the script runs next, and takes the note away. Where there is no note, it returns what the link asks for.
func leftOff(home string, l link) (solo bool, asked link) {
	note := againNote(home, l)
	data, err := os.ReadFile(note)
	os.Remove(note)
	solo, perr := strconv.ParseBool(string(data))
	if err != nil || perr != nil {
		return l.solo, l
	}
	p, _ := pressed(home, l, solo)
	asked = l
	asked.of, asked.mapName, asked.get = p.of, p.mapName, p.get
	return solo, asked
}

// screensArg is the argument at which the launcher's program does no more than say, by its exit status, whether
// Windows has a real main screen (screensKnown): 0 when it has, againStatus when it has none.
const screensArg = "screens"

// screensAsked reports whether a program that starts now finds a real main screen. It runs the launcher's own
// program for that (screensArg): the game is a program that starts, and finds what that one does. Only that
// program's own answer says that there is none. Where it can't be run, fails, or is ended because it said nothing
// within its time, screensAsked reports true, and the launcher starts the game.
func screensAsked(exe string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var exit *exec.ExitError
	return !errors.As(exec.CommandContext(ctx, exe, screensArg).Run(), &exit) || exit.ExitCode() != againStatus
}
