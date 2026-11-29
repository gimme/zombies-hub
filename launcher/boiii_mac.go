package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"zombies/internal/plutonium"
)

// Black Ops III on a Mac. The launcher runs there in the Wine of plutonium-mac-aio, in that project's prefix
// (mac.sh), and starts Black Ops III in the same prefix as it does on Windows: BOIII's program in the game's folder,
// and the line that joins a room's game typed into the window of BOIII's console (boiii.go). What a Mac needs that a
// PC does not is here.
//
//   - Steam. BOIII starts no game where Steam is not installed, and no Mac's prefix has it. The launcher installs it
//     there itself, with Valve's installer, where a PC's player has to (macSteam). plutonium-mac-aio's own launch.sh,
//     which a player starts for Plutonium's online servers, removes Steam from the prefix each time: it does so for
//     the campaign of its beta, whose Steam files Plutonium's own launcher is said to quit over. The launcher looks
//     before each start, and installs Steam again. Black Ops II started and joined a game with Steam there, in the
//     Plutonium of November 2026: the launcher starts that game without Plutonium's launcher.
//   - A video decoder for the game to find, and no video for it to play, where the Mac's Wine decodes none: where the
//     script could not install Wine's module for video (macReady, mac.go: macVideos).
//   - BOIII's console, which BOIII makes in Wine only when asked (boiiiLine).
//   - A name that BOIII takes there (macName).
//   - The game's port asked with Winsock's own calls, as Go makes no UDP socket in that Wine (winsockAsk).

const (
	// steamSetup is Valve's installer of Steam, as Steam's own page has it.
	steamSetup = "https://cdn.akamai.steamstatic.com/client/installer/SteamSetup.exe"
	// boiiiStarting is the file that Black Ops III keeps in its folder while it runs.
	boiiiStarting = "BlackOps3.start"
)

// macName returns the name that a game on BOIII plays under on a Mac, for the name that it would play under on
// Windows (boiiiName): the same, with spaces after a name of fewer than seven characters, up to seven.
//
// BOIII crashed at the game's menu under a shorter name, in the Wine of November 2026 with BOIII 3.1.0: an access
// violation in its thread "server" (boiii.exe + 0x10E1B), some 25 seconds into each start, after which the game
// never answered on its port. Its code there reads eight bytes that hold the start of the player's name, and follows
// them as a pointer when they pass for one: when they point into the game, into BOIII, or between the bounds of the
// thread's stack, which it reads from the thread's block (gs:8 and gs:16). On Windows a name is never between those.
// Wine on a Mac has other values at those two places, and a name of six characters or fewer, read as a number, was
// between them. With a seventh character the number is larger than any address, and BOIII leaves it alone.
//
// The spaces show nowhere. The room's game lists the client by its name without them (server/t7.go: t7StatusLine),
// which is the name that the room knows the player by.
func macName(name string) string {
	for len(name) < 7 {
		name += " "
	}
	return name
}

// macSteam installs Steam in the launcher's Wine prefix on a Mac, where haveBoiii found none: with Valve's installer,
// which starts no Steam. BOIII asks only for Steam's folder and its program. The installer stays in the launcher's
// folder, so that the next time needs no download: Steam goes again whenever plutonium-mac-aio's own launch.sh starts
// (the comment at the top), and a player may then be offline.
func (la *launcher) macSteam(ctx context.Context, srv *server) error {
	la.doing(ctx, srv, "Installing Steam")
	la.say("Installing Steam in this Mac's Wine, which BOIII asks for: it never starts, and needs no account.")
	if err := la.installSteam(ctx, filepath.Join(la.home, "SteamSetup.exe")); err != nil {
		return fmt.Errorf("Black Ops III couldn't be set up on this Mac: %v", err)
	}
	if !la.steam() {
		return errors.New("Black Ops III couldn't be set up on this Mac: Steam's installer ran, and left no Steam " +
			"that BOIII would find.")
	}
	return nil
}

// installSteam installs Steam in the Wine prefix that the program runs in: it runs Valve's installer, the file
// setup, without its windows (/S), which starts no Steam. Where setup is no program yet, it downloads the installer
// from url into it first. Where the installer left Steam's program and no word of it in the registry, where BOIII
// reads Steam's folder, installSteam writes that (registerSteam).
func installSteam(ctx context.Context, client *http.Client, url, setup string) error {
	if head, err := readStart(setup, 2); err != nil || string(head) != "MZ" {
		if err := fetchProgram(ctx, client, url, setup); err != nil {
			return fmt.Errorf("Steam's installer couldn't be downloaded from %s (%v).", url, err)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := exec.CommandContext(ctx, setup, "/S").Run(); err != nil {
		return fmt.Errorf("Steam's installer didn't run to its end (%v).", err)
	}
	if !steamInstalled() {
		if err := registerSteam(); err != nil {
			return fmt.Errorf("Steam's installer left no Steam (%v).", err)
		}
	}
	return nil
}

// readStart returns the first n bytes of a file.
func readStart(file string, n int) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	head := make([]byte, n)
	if _, err := io.ReadFull(f, head); err != nil {
		return nil, err
	}
	return head, nil
}

// fetchProgram downloads the Windows program at url into file. What is no Windows program stays out of file's place.
func fetchProgram(ctx context.Context, client *http.Client, url, file string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	rsp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer rsp.Body.Close()
	if rsp.StatusCode != http.StatusOK {
		return fmt.Errorf("it answered %s", rsp.Status)
	}
	const most = 256 << 20 // Steam's installer is 2 MB
	data, err := io.ReadAll(io.LimitReader(rsp.Body, most+1))
	switch {
	case err != nil:
		return err
	case len(data) > most || !bytes.HasPrefix(data, []byte("MZ")):
		return errors.New("what the address has is no Windows program")
	}
	return writeFile(file, data)
}

// macReady gets a Mac ready for a start of Black Ops III from the game folder dir, by the one test of whether the
// Mac's Wine decodes video (noVideos).
//
//   - The game asks Windows for its video decoder as it starts, and starts no further without one. Where Wine has
//     none, a stand-in answers for it (standInDecoder). Where Wine has its own, the stand-in is taken away, or it
//     would still answer in its place.
//   - The game's folder is made ready (macFolder): with the videos out of the game's way where Wine decodes none,
//     and back in their place where it does.
func (la *launcher) macReady(dir string) error {
	videos := !la.noVideos()
	if err := la.standIn(!videos); err != nil {
		return fmt.Errorf("Black Ops III couldn't be started: the stand-in for Windows' video decoder couldn't be "+
			"set in this Mac's Wine (%v).", err)
	}
	moved, err := macFolder(dir, videos)
	switch {
	case err != nil:
		return fmt.Errorf("Black Ops III couldn't be started: its folder couldn't be made ready for a Mac (%v). "+
			"If the game is open, close it and try again.", err)
	case moved && !videos:
		la.say("Black Ops III plays no videos on this Mac: what Wine needs for them is not installed. Paste the line " +
			"from the room's page into Terminal again to install it. The folder video of the game's folder is now video.off.")
	case moved:
		la.say("Black Ops III plays its videos on this Mac now: they are back in the folder video of the game's folder.")
	}
	return nil
}

// macFolder gets the game's folder dir ready for a start on a Mac. videos says whether the Mac's Wine decodes video
// (macVideos). moved reports whether it moved the game's videos, out of the game's way or back.
//
//   - The game keeps a file in its folder while it runs (boiiiStarting). A game that was closed with Wine leaves the
//     file there, and the next start then asks in a box whether to start in Safe Mode, and waits for a click.
//   - Where Wine decodes no video, the game is to play none: the stand-in for Windows' decoder lets the game start,
//     but the game crashed as it began its first video. With no video in its folder it plays none. The launcher
//     downloads none then (listOf), so the videos here are those of a player's own copy, or of a download from
//     before the launcher left them out. Their folder goes to video.off.
//   - Where Wine decodes video, the videos that an earlier start moved away go back.
func macFolder(dir string, videos bool) (moved bool, err error) {
	if err := os.Remove(filepath.Join(dir, boiiiStarting)); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	from, to := filepath.Join(dir, "video"), filepath.Join(dir, "video.off")
	if videos {
		from, to = to, from
	}
	return moveAll(from, to)
}

// moveAll moves what the folder from has into the folder to: the folder itself where there is no to yet, and else
// each file, in beside what to has. moved reports whether from had anything. The launcher moves the videos of a game
// folder so, out of the game's way and back (macFolder). An empty folder stays: a sync leaves one where it removed
// the videos.
func moveAll(from, to string) (moved bool, err error) {
	entries, err := os.ReadDir(from)
	if err != nil || len(entries) == 0 {
		return false, nil
	}
	if _, err := os.Stat(to); os.IsNotExist(err) {
		return true, plutonium.Rename(from, to)
	}
	for _, e := range entries {
		if err := plutonium.Rename(filepath.Join(from, e.Name()), filepath.Join(to, e.Name())); err != nil {
			return false, err
		}
	}
	os.Remove(from) // empty now
	return true, nil
}
