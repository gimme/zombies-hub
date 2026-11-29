package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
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
//   - Wine's module for video, which plutonium-mac-aio's Wine is built without, and which the launcher installs
//     (haveVideos). Where it can't, a video decoder for the game to find, and no video for it to play (macReady).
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
		la.say("Black Ops III plays no videos on this Mac until Wine's module for them is installed. The folder video " +
			"of the game's folder is now video.off.")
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

// Wine's GStreamer module, for the videos of Black Ops III on a Mac (haveVideos): the archive that
// launcher/mac-videos.sh builds for the commit of plutonium-mac-aio that mac.sh names (aio_commit there), in a release
// of its own (.github/workflows/mac-videos.yml), pinned by its SHA-256. Another commit there needs another build here,
// in the same change. macVideosSHA holds zeros until that release is made and its checksum put here.
const (
	macVideosURL = "https://github.com/gimme/zombies-hub/releases/download/mac-videos-v1/wine-videos.tar.gz"
	macVideosSHA = "0000000000000000000000000000000000000000000000000000000000000000"
)

// macVideosDir is the module's folder in the launcher's folder, and macPluginsDir the folder of the GStreamer plugins
// that the module loads, as mac.sh has them (videos, and plugins/plugins). The script names the first among the
// folders that Wine looks for its modules in (WINEDLLPATH), and its setup makes the second (gst_plugins).
const (
	macVideosDir  = "wine"
	macPluginsDir = "gstreamer/plugins"
)

// macModuleName is the module's file name, for Windows.
const macModuleName = "winegstreamer.dll"

// macModule is Wine's GStreamer module on a Mac, as the launcher installs it there (haveVideos). main sets it for a
// launcher that a Mac's script started.
//
// Wine looks for the module in dir, in x86_64-windows for its Windows half and in x86_64-unix for its Mac half, as
// in its own folders (dlls/ntdll/unix/loader.c: find_builtin_dll). A program asks Windows for the module by its name,
// which Windows looks for in system32. Wine keeps a copy of each of its own modules there, and the launcher puts one
// there for this one too: without it regsvr32 found the module nowhere (in the trial of November 2026). With it,
// Wine loads the module from dir all the same. regsvr32 then writes into the prefix's registry which decoders the
// module has, and that is how the game's video finds the one for H.264. The module loads GStreamer's plugins from
// plugins.
type macModule struct {
	url, sha string // the module's archive, and the archive's SHA-256 in hex
	dir      string
	plugins  string
	system32 string // the Wine prefix's system32
	// register registers the module of system32 with this file name in the prefix, as Windows' regsvr32 does.
	register func(name string) error
}

// pluginsReady reports whether the folder of GStreamer's plugins for the module is there.
func (m *macModule) pluginsReady() bool {
	plugins, err := os.ReadDir(m.plugins)
	return err == nil && len(plugins) > 0
}

// works reports whether the Mac has all that Black Ops III's videos need: GStreamer's plugins, and the module in its
// folder with its copy in system32 and its record of the archive that it came from. install writes that record last,
// once it has registered the module. With sha, the module is to be the build of the archive with that checksum.
// Without it, any build will do.
func (m *macModule) works(sha string) bool {
	if !m.pluginsReady() || !isFile(filepath.Join(m.dir, "x86_64-unix", "winegstreamer.so")) {
		return false
	}
	dll, err1 := os.ReadFile(filepath.Join(m.dir, "x86_64-windows", macModuleName))
	copied, err2 := os.ReadFile(filepath.Join(m.system32, macModuleName))
	record, err3 := os.ReadFile(filepath.Join(m.dir, ".sha"))
	had := strings.TrimSpace(string(record))
	return err1 == nil && err2 == nil && err3 == nil && bytes.Equal(dll, copied) && had != "" && (sha == "" || had == sha)
}

// install installs the module from archive, whose SHA-256 is sha. It puts the module's two halves into a new
// folder, then the copy of its Windows half into system32, then the new folder in the place of the module's, and then
// registers the module. It records sha last. A failure until the copy is in place leaves the module from before as
// it was. A failure after that leaves no module at all.
func (m *macModule) install(archive []byte, sha string) error {
	dll, so, err := moduleFiles(archive)
	if err != nil {
		return err
	}
	tmp := m.dir + ".new"
	os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	if err := writeFile(filepath.Join(tmp, "x86_64-windows", macModuleName), dll); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(tmp, "x86_64-unix", "winegstreamer.so"), so); err != nil {
		return err
	}
	copied := filepath.Join(m.system32, macModuleName)
	if err := writeFile(copied, dll); err != nil {
		return err
	}
	// From here on, the module is the new one or none.
	os.RemoveAll(m.dir)
	err = plutonium.Rename(tmp, m.dir)
	if err == nil {
		if err = m.register(macModuleName); err != nil {
			err = fmt.Errorf("regsvr32 couldn't register it (%v)", err)
		}
	}
	if err == nil {
		err = writeFile(filepath.Join(m.dir, ".sha"), []byte(sha+"\n"))
	}
	if err != nil {
		os.RemoveAll(m.dir)
		os.Remove(copied)
	}
	return err
}

// moduleFiles returns the module's two halves from its archive, a .tar.gz: the Windows half
// (x86_64-windows/winegstreamer.dll) and the Mac half (x86_64-unix/winegstreamer.so). It passes over the rest.
func moduleFiles(archive []byte) (dll, so []byte, err error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, nil, fmt.Errorf("the module's archive can't be read (%v)", err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("the module's archive can't be read (%v)", err)
		}
		var into *[]byte
		switch path.Clean(h.Name) {
		case "x86_64-windows/" + macModuleName:
			into = &dll
		case "x86_64-unix/winegstreamer.so":
			into = &so
		default:
			continue
		}
		if *into, err = io.ReadAll(io.LimitReader(tr, 64<<20)); err != nil {
			return nil, nil, fmt.Errorf("the module's archive can't be read (%v)", err)
		}
	}
	if len(dll) == 0 || len(so) == 0 {
		return nil, nil, errors.New("the module's archive has no module in it")
	}
	return dll, so, nil
}

// haveVideos gets a Mac ready to play Black Ops III's videos, before each start of the game there (haveBoiii). It sets
// whether the game plays them (macVideos), which all that the launcher does about them on a Mac goes by (noVideos).
//
// plutonium-mac-aio builds its Wine without Wine's GStreamer module, and that Wine decodes no video without it. The
// launcher installs the build of the module that this release names (macModule), where the Mac has another build or
// none, as it installs Steam there, with what it does on the room's button. The archive is a few MB. Where it can't be
// installed, as with no internet, a module that the Mac had stays, and the game plays without videos where there is
// none. The launcher tries again before the next start. The plugins of GStreamer's are links to those of
// plutonium-mac-aio's wrapper, which only the script makes (mac.sh: gst_plugins). Without them the launcher installs
// nothing.
func (la *launcher) haveVideos(ctx context.Context, srv *server) {
	m := la.module
	if m == nil {
		return
	}
	defer func() { la.macVideos = m.works("") }()
	if !m.pluginsReady() {
		la.say("Black Ops III plays without its videos on this Mac: GStreamer's plugins for them are not in %s.", m.plugins)
		return
	}
	if m.works(m.sha) {
		return
	}
	la.doing(ctx, srv, "Getting video support")
	la.say("Getting what Black Ops III's videos need on this Mac: Wine's module for them...")
	archive, err := la.download(ctx, m.url, 2*time.Minute, 64<<20)
	if err == nil && sha256Hex(archive) != m.sha {
		err = errors.New("what was downloaded is not the build of it that this launcher names")
	}
	if err == nil {
		err = m.install(archive, m.sha)
	}
	if err != nil {
		la.say("Wine's module for Black Ops III's videos couldn't be installed: %v. The launcher tries again before "+
			"the next game.", err)
	}
}

// sha256Hex returns the SHA-256 of data, in hex.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// regsvr32 registers the module of the prefix's system32 with the file name name, in the Wine prefix that the
// launcher runs in, with Windows' regsvr32 and no window. It runs in the launcher's environment, in which the script
// names the module's folder for Wine (macModule).
func regsvr32(name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return exec.CommandContext(ctx, "regsvr32", "/s", name).Run()
}
