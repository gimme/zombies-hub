package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A game on Plutonium keeps its player's settings in Plutonium's folder (storage/t5, storage/t6), apart from the
// game's files. A PC's first game there finds none, and takes its settings from elsewhere, and neither place suits:
//
//   - The settings of the player's own copy of the game, in the folder that the game reads its files from (players).
//     They are what the game was last played with there, perhaps years ago: its volumes, its keys, and a window for
//     the screen of then. One such copy of Black Ops had the voices turned off, and its player heard no zombie.
//   - Where the copy has none, as the game files that the launcher downloads have none: what the game picks for the
//     PC, by the processor and the graphics card as it measures them. Black Ops is a game of 2010, and Black Ops II
//     one of 2012. On Plutonium, both measured a Ryzen 7 7800X3D at 0.03 GHz, and Black Ops knows no graphics card
//     made since (configure.csv, in its main/iw_00.iwd). So a PC of today gets what the least PC of then got. Black
//     Ops takes the full screen at 1024x768 or less and at 60 Hz, with 85 frames a second at most and the fewest
//     corpses. Black Ops II is a window of 800x600, with no anti-aliasing and no ambient occlusion, and the least of
//     its shadows, its depth of field and its texture filtering.
//
// In both, a press of the key to aim switches the aim on, and the next one off.
//
// So the launcher gives a game its first settings itself (firstSettings), as it starts the game, where Plutonium's
// folder has none. What is there stays as it is: it is the player's own, from an earlier game or from Plutonium's own
// launcher. The settings are a window without borders over the PC's main screen, in the screen's own mode, the best
// of the game's graphics, and the right mouse button aiming for as long as it is held, as it does in the browser's
// game. The two games keep their settings in different ways, so the launcher gives them in different ways.
//
// # Black Ops
//
// Black Ops has all of its settings in one config, players/config.cfg, which it reads as it starts and writes as the
// player changes a setting. The launcher writes the first one (t5FirstConfig). It has:
//
//   - The window: r_noborder, which is Plutonium's, takes the borders off. The game takes the window's size from
//     r_mode, and its place from vid_xpos and vid_ypos, and the main screen is the one at 0, 0. r_displayRefresh is
//     for a player who goes over to the full screen in the game's options: it is then at the screen's own rate.
//   - No wait for the screen before each frame (r_vsync), and at most 200 frames a second, where the game's defaults
//     are to wait and 85. Those two are Black Ops II's own defaults on Plutonium. A frame that waits is shown later,
//     and the player's aim with it. Such a window is drawn through Windows' compositor, which shows whole frames
//     whether the game waits or not.
//   - The best of the game's own table: the row of the fastest processor, and the row of the best graphics card. The
//     table has two settings more, r_lodScaleSkinned and r_lodScaleRigid, both 1 in every row: Plutonium's game keeps
//     neither in its config.
//   - Over the table, the most corpses that the options menu offers (16, where the table's most is 10), and the best
//     texture filtering, as the browser's game recommends it (bo1-zombies/src/qcommon/common.cpp: Com_SetRecommended).
//   - com_recommendedSet, which tells the game that its recommended settings are set: it then sets none over these.
//     com_first_time_pc tells it that this is not its first start, as the Mac's first config does.
//   - The key to aim (aimHeld). The game sets its default keys before it reads the config, so the config's line
//     changes that key alone.
//
// It has no volumes: the engine's are full.
//
// # Black Ops II
//
// Black Ops II has its window and its graphics in a profile, players/hardware_zm.chp: a binary file, which the game
// writes as it ends, when the player quits it or closes its window. A game that was ended as Task Manager ends one
// left none, so the launcher closes a game with the console's quit (plutoniumGame). Without a profile, the game picks
// those settings anew as it starts, over what its config says (players/plutonium_zm.cfg): a first config with them
// kept only the window's size. A setting on the game's command line does count over what the game picks, and goes
// into the profile with the rest as the game ends: the next start, with nothing on its command line, had them all.
//
// So for as long as Plutonium's folder has no profile, the launcher puts the first settings on the command line of
// each game that it starts (t6FirstLine). Once a game has ended, the profile has them, with what the player changed
// in the game's options, and the launcher gives none. They are:
//
//   - The window: r_fullscreen 2 is the game's window without borders over the screen, and r_mode its size.
//   - The most that the game takes of its shadows, its depth of field and its texture filtering (2 of 0 to 2), its
//     ambient occlusion, and four samples of anti-aliasing, as Black Ops has.
//
// The game's own defaults are no wait for the screen and 200 frames a second at most, which stay. Its keys are in a
// file of their own, players/bindings_zm.bdg, which it reads after its default keys. The launcher writes the first
// one, with the key to aim alone, where Plutonium's folder has none.
//
// # A Mac
//
// On a Mac the launcher gives none of this. The script that runs it there writes Black Ops' first config, with what
// plays well on an Apple GPU, and an empty profile for Black Ops II, which then picks its own settings, and the key to
// aim of both (mac.sh: profile).

// The files of a game's settings on Plutonium, by their paths in Plutonium's folder: Black Ops' config, and the
// profile and the keys of Black Ops II's Zombies.
const (
	t5Config  = "storage/t5/players/config.cfg"
	t6Profile = "storage/t6/players/hardware_zm.chp"
	t6Keys    = "storage/t6/players/bindings_zm.bdg"
)

// aimHeld is the line of a game's config, or of its file of keys, that has the right mouse button aim for as long as
// it is held.
const aimHeld = `bind MOUSE2 "+speed_throw"`

// t5Settings are the settings of Black Ops' first config that are the same on every PC, in the file's order.
var t5Settings = [][2]string{
	{"com_first_time_pc", "0"}, {"com_recommendedSet", "1"},
	{"r_vsync", "0"}, {"com_maxfps", "200"},
	// the table's row of the best graphics card
	{"r_rendererPreference", "Default"}, {"sm_enable", "1"}, {"r_zfeather", "1"}, {"r_glow_allowed", "1"},
	{"r_distortion", "1"}, {"r_aaSamples", "4"}, {"r_specular", "1"}, {"drew_notes", "4"},
	// the table's row of the fastest processor, but for the corpses
	{"r_gfxopt_water_simulation", "1"}, {"r_gfxopt_dynamic_foliage", "1"}, {"ai_corpseCount", "16"},
	{"g_useGear", "1"}, {"ragdoll_enable", "1"}, {"fx_marks", "1"}, {"r_lodBiasSkinned", "0"},
	{"r_lodBiasRigid", "0"}, {"r_picmip_water", "0"}, {"animated_trees_enabled", "1"}, {"snd_khz", "44"},
	{"snd_enableEq", "1"},
	// 16 samples for every texture, and a blend between two levels of detail for every texture
	{"r_texFilterAnisoMin", "16"}, {"r_texFilterMipMode", "Force Trilinear"},
}

// t6Settings are the graphics settings that the launcher gives Black Ops II for its first start, after the window's.
var t6Settings = [][2]string{
	{"r_aaSamples", "4"}, {"r_dofHDR", "2"}, {"r_ssao", "1"}, {"r_texFilterQuality", "2"}, {"sm_spotQuality", "2"},
	{"sm_sunQuality", "2"},
}

// t5FirstConfig returns Black Ops' first config for a PC whose main screen is width by height pixels, and refreshes
// hertz times a second, or 0 where that is not known.
func t5FirstConfig(width, height, hertz int) string {
	var b strings.Builder
	set := func(name, value string) { fmt.Fprintf(&b, "seta %s \"%s\"\n", name, value) }
	set("r_fullscreen", "0")
	set("r_noborder", "1")
	set("r_mode", fmt.Sprintf("%dx%d", width, height))
	if hertz > 1 { // Windows says 0 or 1 for a screen at the rate of its hardware
		set("r_displayRefresh", fmt.Sprintf("%d Hz", hertz))
	}
	set("vid_xpos", "0")
	set("vid_ypos", "0")
	for _, s := range t5Settings {
		set(s[0], s[1])
	}
	b.WriteString(aimHeld + "\n")
	return b.String()
}

// t6FirstLine returns the part of Black Ops II's command line that has its first settings, for a PC whose main screen
// is width by height pixels. It begins with a space, to follow the rest of the line (aloneLine).
func t6FirstLine(width, height int) string {
	var b strings.Builder
	set := func(name, value string) { fmt.Fprintf(&b, " +set %s %s", name, value) }
	set("r_fullscreen", "2")
	set("r_mode", fmt.Sprintf("%dx%d", width, height))
	for _, s := range t6Settings {
		set(s[0], s[1])
	}
	return b.String()
}

// missing reports whether there is no file at all at file: neither one of the player's nor one that can't be told.
func missing(file string) bool {
	_, err := os.Lstat(file)
	return os.IsNotExist(err)
}

// firstSettings gives the game of the title t its first settings, where the PC's copy of Plutonium has none, as the
// launcher is about to start the game. It writes the files that have them, and returns what of them goes on the game's
// command line (aloneLine), or "". It gives none on a Mac, and none where Windows doesn't say the size of the main
// screen: the game then starts as it does by itself. So it does when a file can't be written, which the launcher only
// says.
func (la *launcher) firstSettings(t *title) string {
	if la.mac != "" || la.screen == nil {
		return ""
	}
	width, height, hertz := la.screen()
	if width <= 0 || height <= 0 {
		return ""
	}
	in := func(path string) string { return filepath.Join(la.plutonium, filepath.FromSlash(path)) }
	write := func(file, text string) bool {
		if err := writeFile(file, []byte(text)); err != nil {
			la.say("%s starts with the settings it picks itself: the launcher couldn't write its first ones: %v", t.name, err)
			return false
		}
		return true
	}
	const has = "%s has no settings on this PC's Plutonium yet. It starts with the launcher's: a window without " +
		"borders over the main screen (%dx%d), the best graphics, and the right mouse button held to aim. "
	switch t {
	case titleT5:
		if file := in(t5Config); missing(file) && write(file, t5FirstConfig(width, height, hertz)) {
			la.say(has+"Every volume is full. The game's options change them.", t.name, width, height)
		}
	case titleT6:
		if file := in(t6Keys); missing(file) {
			write(file, aimHeld+"\n")
		}
		if missing(in(t6Profile)) {
			la.say(has+"The game saves them, with what its options change, when it is closed.", t.name, width, height)
			return t6FirstLine(width, height)
		}
	}
	return ""
}
