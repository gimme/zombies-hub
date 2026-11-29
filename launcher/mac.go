package main

import (
	"bytes"
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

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
