package main

import (
	"errors"
	"path"
	"strconv"
	"strings"
)

// On a Mac the launcher runs in Wine, which the script mac.sh starts it in. The launcher updates itself there as it
// does on Windows (update.go), but the script does not: it changes only when the player pastes the room's line into
// Terminal again, which fetches the latest release's script and runs its setup. That setup also brings
// plutonium-mac-aio, which has the Wine, to the commit that the script names.
//
// So the script says which version it is, in the variable macEnv, as it starts the launcher. A build of the launcher
// that needs a later script (macNeeds) does not play. It ends, and the player's room shows the line for Terminal
// (launcherapi.Report: Setup). A launcher that no script started, as on Windows, has no such variable.

// macEnv is the variable in which mac.sh gives the launcher the script's version (mac_version there).
const macEnv = "ZOMBIES_LAUNCHER_MAC"

// macNeeds is the lowest version of mac.sh that this build of the launcher plays with. Raise it to the script's
// mac_version when a change to the script is one that the launcher or the game needs, such as another commit of
// plutonium-mac-aio for a later Plutonium. TestMacScript checks that the script is of that version at least. Version
// 2 is the first for Black Ops III: it sets what Wine's GStreamer module needs, for that game's videos (macVideos).
const macNeeds = 2

// macEngineEnv is the variable in which the script names the folders of Wine's own libraries, for Wine, with colons
// between them: the one of its Windows libraries, and the one of its Mac libraries (mac.sh: wine_env).
const macEngineEnv = "WINEDLLPATH"

// macVideos reports whether the Wine that the launcher runs in on a Mac decodes video: whether it has Wine's
// GStreamer module (winegstreamer.so) among its Mac libraries, which engine names (macEngineEnv). plutonium-mac-aio
// builds its Wine without the module, and the module is to be added to it.
//
// This is the one test of it, and all that the launcher does about a game's videos on a Mac goes by it
// (launcher.noVideos): whether a stand-in answers for Windows' video decoder and whether the videos of Black Ops III
// are out of the game's way (macReady), and whether the launcher downloads them (listOf). So nothing of this changes
// once that Wine has the module: what is left to write then is what gets the module into the Wine and registers it
// in the prefix (docs/development.md). The script sets what GStreamer needs of the Mac already (mac.sh: wine_env),
// as the script is the part that does not update itself.
func macVideos(engine string) bool {
	for _, dir := range strings.Split(engine, ":") {
		if strings.HasSuffix(strings.TrimRight(dir, "/"), "-unix") && isFile(unixFile(path.Join(dir, "winegstreamer.so"))) {
			return true
		}
	}
	return false
}

// errSetup is the error of a launcher that runs on a Mac through a script older than it needs (macNeeds).
var errSetup = errors.New("This Mac's Zombies Launcher needs an update: paste the line from the room's page into Terminal again.")

// macOld reports whether the launcher runs on a Mac through a script older than this build needs. mac is the
// script's version, as macEnv has it, or "" where no script started the launcher.
func macOld(mac string) bool {
	if mac == "" {
		return false
	}
	v, err := strconv.Atoi(mac)
	return err != nil || v < macNeeds
}
