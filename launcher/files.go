package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"zombies/internal/launcherapi"
)

// hasT6 reports whether dir is a copy of Black Ops II with its Zombies (title.has).
func hasT6(dir string) bool { return titleT6.has(dir) }

// steamLibrary matches a library's line in libraryfolders.vdf. The folder on such a line has a drive or a slash in
// it. An app's line, which has had the app's id and its size since 2021, has neither.
var steamLibrary = regexp.MustCompile(`(?m)^\s*"(?:path|\d+)"\s+"([^"]*[:\\/][^"]*)"`)

// steamLibraries returns the folders that a game may be in, for a Steam that is installed in steam: folder is the
// name of the game's folder among a library's games (title.folder). They are the game's folder in Steam's own
// library, and in each other library that Steam's list of libraries names. The list is steamapps/libraryfolders.vdf.
// It has a line for each library, with "path" and the library's folder, and with the backslashes doubled. Before 2021
// the line had a number in place of "path".
func steamLibraries(steam, folder string) []string {
	dirs := []string{filepath.Join(steam, "steamapps", "common", folder)}
	data, err := os.ReadFile(filepath.Join(steam, "steamapps", "libraryfolders.vdf"))
	if err != nil {
		return dirs
	}
	for _, m := range steamLibrary.FindAllStringSubmatch(string(data), -1) {
		library := strings.ReplaceAll(m[1], `\\`, `\`)
		dirs = append(dirs, filepath.Join(library, "steamapps", "common", folder))
	}
	return dirs
}

// ownCopy returns the folder of the player's own copy of the run's title, or "" when there is none. It is the folder
// that the player named, or else a folder where Steam installed the game.
func (la *launcher) ownCopy() string { return la.cfg.ownCopy(la.title(), la.copies) }

func (c config) ownCopy(t *title, copies func(*title) []string) string {
	named := *c.own(t)
	if named == "none" {
		return ""
	}
	if t.has(named) {
		return named
	}
	for _, dir := range copies(t) {
		if t.has(dir) {
			return dir
		}
	}
	return ""
}

// gameIn returns the folder of the player's own copy of the title t in dir, a folder that they chose, or "" when it
// has none. That is dir itself, or the game's folder in it where a Steam library has it: dir may be the folder of
// the library, or of its steamapps, or the folder above the game's. A folder with game files that the launcher
// downloaded is not the player's own copy, as in gameFiles.
func gameIn(t *title, dir string) string {
	if dir == "" {
		return ""
	}
	for _, d := range []string{dir, filepath.Join(dir, t.folder), filepath.Join(dir, "steamapps", "common", t.folder),
		filepath.Join(dir, "common", t.folder)} {
		if t.has(d) && !isFile(filepath.Join(d, syncFile)) {
			return d
		}
	}
	return ""
}

// downloadIn returns the folder of the game files of the title t that the launcher downloaded, in dir, a folder that
// the player chose, or "" when it has none. That is dir itself, or the folder that the launcher makes in it for them
// (into). The launcher's record of what it downloaded is in the folder (syncFile), so a folder that the player moved
// is still one that the launcher knows, and its downloads go on there. The record is of t when the folder is a copy
// of the game, or the record names a file by which the launcher knows the game (title.marks): the other title's
// download is not this one's.
func downloadIn(t *title, dir string) string {
	if dir == "" {
		return ""
	}
	for _, d := range []string{dir, filepath.Join(dir, t.folder)} {
		if state, _, ok := synced(d); ok && (t.has(d) || state.names(t)) {
			return d
		}
	}
	return ""
}

// names reports whether the record names a file by which the launcher knows the title t (title.marks), as a file
// that the launcher downloaded or began to.
func (s syncState) names(t *title) bool {
	for _, mark := range t.marks {
		for path := range s.Files {
			if strings.EqualFold(path, mark) {
				return true
			}
		}
		for path := range s.Parts {
			if strings.EqualFold(path, mark) {
				return true
			}
		}
	}
	return false
}

// into returns the folder for the game files of the title t when the player chose dir for the launcher to download
// them to: dir itself when it is empty or not there yet. Otherwise it is a folder in dir, named as Steam names the
// game's. The game's files, 9 GB of them and more, then don't mix with what dir has, as a disk's root has.
func into(t *title, dir string) string {
	if entries, err := os.ReadDir(dir); err != nil || len(entries) == 0 {
		return dir
	}
	return filepath.Join(dir, t.folder)
}

// samePath reports whether a and b name the same folder, as Windows compares names: without regard to case.
func samePath(a, b string) bool { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }

// plain reports whether the game can read its files under dir: whether dir has only plain ASCII letters. The game
// reads its files by names in the PC's old code page, and finds none under a folder with another letter, as the
// folder of a Windows user named Zoë has.
func plain(dir string) bool {
	return !strings.ContainsFunc(dir, func(r rune) bool { return r > 0x7e })
}

// plainFolder returns dir, the folder where the launcher is to keep the game files of the title t. When the game
// can't read files under dir (plain), plainFolder returns a folder at the root of the same disk instead.
func plainFolder(t *title, dir string) string {
	if plain(dir) {
		return dir
	}
	return filepath.Join(filepath.VolumeName(dir)+string(filepath.Separator), appName, t.id)
}

// notPlain says why the game can't use a folder that the player chose: its path has a letter that the game can't
// read (plain).
const notPlain = "The path has a character other than A to Z (such as é or я), which the game can't read."

// downloads returns the folder where the launcher keeps the game files it downloads of the run's title: the folder
// named after the title in its own folder (t6, t7), or the folder that the player named.
func (la *launcher) downloads() string { return la.cfg.downloads(la.title(), la.home) }

func (c config) downloads(t *title, home string) string {
	if named := *c.files(t); named != "" {
		return named
	}
	return ownFolder(t, home)
}

// ownFolder returns the folder in the launcher's own folder, home, where it keeps the game files it downloads of the
// title t, unless the player named another.
func ownFolder(t *title, home string) string { return plainFolder(t, filepath.Join(home, t.id)) }

// need is what the game is to have of the title's maps for what the player plays now: the map of their room, or the
// one that they picked to play alone. zone is the map's zone among the title's (launcherapi.Title), and pack the part
// of the server's game files that only that map needs (launcherapi.File), or "" where the server sends the title's
// files in one. Either may be "": a run knows the zone of a room's map, and the pack of a map that the player picked,
// and the server's list of its game files gives the other (resolve).
type need struct{ zone, pack string }

// resolve completes n from the server's list of the title's game files, of which zones are the title's maps' zones:
// a zone's pack is its file's in the list, and a pack's zone is the title's zone that is of the pack.
func (n need) resolve(list *launcherapi.Files, zones []string) need {
	for _, f := range list.Files {
		switch {
		case n.zone != "" && f.Path == n.zone:
			n.pack = f.Pack
		case n.zone == "" && n.pack != "" && f.Pack == n.pack && slices.Contains(zones, f.Path):
			n.zone = f.Path
		}
	}
	return n
}

// packsFor returns the packs of the server's list that the folder dir is to have, and their size: the pack that every
// map needs (""), the pack of each map that the folder has already (the maps whose zones it has, of zones), which a
// sync keeps the same as the server's, and the pack that the player needs now. A list in one pack is wanted whole.
func packsFor(list *launcherapi.Files, zones []string, dir string, n need) (packs map[string]bool, bytes int64) {
	packs = map[string]bool{"": true, n.pack: true}
	for _, f := range list.Files {
		if f.Pack != "" && slices.Contains(zones, f.Path) && hasZone(dir, f.Path) {
			packs[f.Pack] = true
		}
	}
	for _, f := range list.Files {
		if packs[f.Pack] {
			bytes += f.Size
		}
	}
	return packs, bytes
}

// listOf asks the server for the list of the game files of the title t, as this launcher takes them. On a Mac whose
// Wine decodes no video (noVideos), it takes none of Black Ops III's videos: the game plays none there, and one in
// its folder crashes it (macFolder). A sync so downloads none, and removes those that a sync from before left in the
// folder, by the launcher's record of them. The sizes that the launcher says of a download are without them too. Once
// that Wine decodes video, the list is the server's again, and the next sync downloads the videos.
func (la *launcher) listOf(ctx context.Context, srv *server, t *title) (*launcherapi.Files, error) {
	list, err := srv.files(ctx, t)
	if err != nil || !la.noVideos() || t != titleT7 {
		return list, err
	}
	list.Files = slices.DeleteFunc(list.Files, func(f launcherapi.File) bool {
		return strings.HasPrefix(strings.ToLower(f.Path), "video/")
	})
	return list, nil
}

// gameFiles returns the folder of the game files of the run's title that the player's game runs on. It is the
// player's own copy, as it is, when they have one. Otherwise, when the server sends the title's game files, it is the
// launcher's folder. The launcher downloads that folder from the server and keeps it the same as the server's (sync):
// all of a title that the server sends in one, and of one that it sends in packs, what every map needs, with the maps
// that the folder has and the one that the player needs now (n).
//
// It downloads only in a run that a Download button of the page started (get), which says the size: the room's, or
// Play local's, of the game or of one of its maps, or that the menu's Download started, for a folder that the
// player chose (pickGame). It downloads them into its own folder, or into that one, and asks nothing. Any other
// run downloads nothing but what keeps the folder the same as the server's, and asks nothing either: the launcher
// reports what the PC lacks, and the page offers its download, as the server sends it (server/launcher.go: pcLacks).
// That is the game, where the PC has no copy of it (noGame), or the map. So a room that goes over to another game or
// map costs no player a download that they didn't ask for, and opens no window on their PC. The tray's menu points
// the launcher at a copy of the game that it doesn't find, or at another folder for the download (menu.go:
// chooseFolder). A Download of a map that the player's own copy lacks has the launcher download the server's game
// files, and play from them from then on (the config's folder of their own copy is "none"): the menu chooses the copy
// again.
func (la *launcher) gameFiles(ctx context.Context, srv *server, l link, play *launcherapi.Play, n need, get bool) (dir string, err error) {
	t := la.title()
	says := info(play, t)
	la.finding(says.Downloads)
	defer func() { la.found(dir) }()
	la.loadConfig() // the player may have chosen a folder in the tray's menu since the run began
	if own := la.ownCopy(); own != "" {
		la.say("%s: your own copy, in %s", t.name, own)
		if says.Downloads {
			la.lacks(ctx, srv, own, says.Zones)
		}
		if !get || !says.Downloads || n.zone == "" && n.pack == "" || n.zone != "" && hasZone(own, n.zone) {
			return own, nil
		}
		list, err := la.listOf(ctx, srv, t)
		if err != nil {
			return "", err
		}
		if n = n.resolve(list, says.Zones); hasZone(own, n.zone) {
			return own, nil
		}
		la.say("%s: your copy lacks the map, so the game files come from %s from now on.", t.name, l.host)
		if err := la.change(func(c *config) { *c.own(t) = "none" }); err != nil {
			return "", err
		}
		// until the download is done, the PC lacks what the game needs
		la.prepared = false
		srv.setReady(false)
	}
	dir = la.downloads()
	first := !isFile(filepath.Join(dir, launcherapi.StateFile))
	if !says.Downloads {
		if !first && t.has(dir) {
			la.say("%s: the game files this PC downloaded, in %s", t.name, dir)
			return dir, nil
		}
		return "", la.noGame(false)
	}
	if first && !get {
		return "", la.noGame(true)
	}
	list, err := la.listOf(ctx, srv, t)
	if err != nil {
		return "", err
	}
	if n = n.resolve(list, says.Zones); !get && !hasZone(dir, n.zone) {
		la.say("%s: the game files this PC downloaded lack the map. The page's Download button gets it.", t.name)
		n = need{}
	}
	packs, bytes := packsFor(list, says.Zones, dir, n)
	if first {
		la.say("%s: its game files come from %s, %s, into", t.name, l.host, megabytes(bytes))
		la.say("  %s", dir)
	}
	got, err := la.sync(ctx, srv, dir, list, packs, says.Zones)
	if err != nil {
		return "", err
	}
	if !got {
		la.say("%s: the game files this PC downloaded, in %s", t.name, dir)
	} else if setup := filepath.Join(dir, "redist", "DirectX", "DXSETUP.exe"); first && t.onPlutonium() && isFile(setup) {
		la.say("")
		la.say("Should the game say a file is missing as it starts (d3dx9_43.dll, XINPUT1_3.dll, MSVCR100.dll): it needs")
		la.say("DirectX's or Visual C++'s libraries, which the game's own installers have. Run them once:")
		la.say("  %s", setup)
		if vc := filepath.Join(dir, "redist", "vcredist_x86.exe"); isFile(vc) { // Black Ops needs none
			la.say("  %s", vc)
		}
	}
	return dir, nil
}

// noGame is what gameFiles returns for a PC that has no copy of the run's title: none of the player's own that the
// launcher found, and no game files that it downloaded, or none that it may download now. It says what gets the
// game. A run that waits for the room's game tells the server so (server.setNone), and the page offers the game's
// download where the server sends it, or says the rest: noGame is no failure there (play).
type noGame struct{ text string }

func (e noGame) Error() string { return e.text }

func (la *launcher) noGame(sends bool) error {
	t := la.title()
	if sends {
		return noGame{fmt.Sprintf("Couldn't find %s on this PC. The page's Download button gets its game files.", t.name)}
	}
	if la.mac != "" {
		return noGame{fmt.Sprintf("Couldn't find %s on this Mac. Copy its folder from a Windows PC, and choose it in the "+
			"launcher's menu.", t.name)}
	}
	return noGame{fmt.Sprintf("Couldn't find %s on this PC. Install it with Steam, or choose its folder in the launcher's "+
		"menu.", t.name)}
}

// hasZone reports whether the game folder dir has a zone: a game file by which the server tells that a copy of the
// game has a map (launcherapi.Title: Zones). A name that is no file's path under the folder counts as one it has, so
// that the launcher asks nothing about it.
func hasZone(dir, zone string) bool {
	return zone == "" || !launcherapi.LocalPath(zone) || isFile(filepath.Join(dir, filepath.FromSlash(zone)))
}

// zonesIn returns those of the server's zones that the game folder dir has, for the server (server.setHas).
func zonesIn(dir string, zones []string) []string {
	var has []string
	for _, zone := range zones {
		if launcherapi.LocalPath(zone) && isFile(filepath.Join(dir, filepath.FromSlash(zone))) {
			has = append(has, zone)
		}
	}
	return has
}

// checking is the step that the launcher is at while it sees to the game files (doing).
const checking = "Checking files"

// gameFolder is the folder that the player chose for a title in the tray's menu (pickGame): own, the folder of their
// own copy of the game, or files, the folder of the game files that the launcher downloads. get is set where they
// asked for the game's download to files.
type gameFolder struct {
	own, files string
	get        bool
}

// pickGame asks the player for the folder of the title t, in Windows' folder picker: the folder that the game is in,
// or one for the launcher to download it to. The menu has one item for both, so the player has one folder to think of
// for a game. pickGame takes
//   - their own copy of the game, in the folder they chose or where a Steam library has it there (gameIn);
//   - the game files that the launcher downloaded, in a folder that the player moved them to (downloadIn). The
//     launcher moves no game files itself: its record of what it downloaded is in the folder, so it goes on from
//     there, with the maps that the folder has;
//   - a folder without the game, for the launcher to download the game to (into), when the player asks for that with
//     the question's "Download it there". The question has that answer where the launcher can download now: the run
//     is at the title, its server sends the title's game files (gameState.sends), and the launcher has downloaded
//     none of them. Game files that it downloaded stay the ones it uses until the player moves or deletes them, so
//     they are in one folder, which the menu shows.
//
// For any other folder it says that the game isn't there, or can't run from there, and offers to choose again. It
// returns no folder when the player cancelled. The menu runs beside the run, so pickGame writes nothing to the run's
// log.
func (la *launcher) pickGame(t *title) (gameFolder, error) {
	var sends bool
	la.share(t, func(s *gameState) { sends = s.sends })
	la.cfgLock.Lock()
	c := la.readConfig()
	la.cfgLock.Unlock()
	_, bytes, _ := synced(c.downloads(t, la.home))
	downloads := sends && bytes == 0 && t == la.title()
	title := fmt.Sprintf("Choose your %s folder (the one with %s in it)", t.name, t.exe)
	if downloads {
		title = fmt.Sprintf("Choose your %s folder, or a folder to download the game to", t.name)
	}
	for {
		dir, err := la.pick(title)
		if err != nil {
			return gameFolder{}, fmt.Errorf("Windows' folder picker couldn't be opened: %v", err)
		}
		if dir == "" {
			return gameFolder{}, nil
		}
		own, files := gameIn(t, dir), downloadIn(t, dir)
		missing := fmt.Sprintf("%s isn't in that folder.\n\n%s", t.name, dir)
		problem := missing + fmt.Sprintf("\n\nPick the folder with %s in it.", t.exe)
		switch to := into(t, dir); {
		case own != "" && plain(own):
			return gameFolder{own: own}, nil
		case own == "" && files != "" && plain(files):
			return gameFolder{files: files}, nil
		case own != "" || files != "":
			if own == "" {
				own = files
			}
			problem = fmt.Sprintf("%s can't run from that folder.\n\n%s\n\n%s Move the game somewhere like "+
				"%s.", t.name, own, notPlain, t.example)
		case downloads && filepath.IsAbs(dir) && plain(to):
			switch la.downloadTo(t, missing, to) {
			case 0:
				continue
			case 1:
				return gameFolder{files: to, get: true}, nil
			}
			return gameFolder{}, nil
		}
		if !la.chooseAgain(problem) {
			return gameFolder{}, nil
		}
	}
}

// downloadTo tells the player that the folder they chose has no game of the title t (missing), where the launcher
// can download the game there, to the folder to. They choose another folder (0), or have the launcher download the
// game (1), or cancel (-1).
func (la *launcher) downloadTo(t *title, missing, to string) int {
	if la.choose != nil {
		return la.choose(missing, []string{"Choose another folder…", "Download it there"})
	}
	if la.confirm(missing + "\n\nChoose another folder?") {
		return 0
	}
	if la.confirm(fmt.Sprintf("Download %s to this folder?\n\n%s", t.name, to)) {
		return 1
	}
	return -1
}

// chooseAgain tells the player what is wrong with the folder they chose, and returns whether they choose another.
func (la *launcher) chooseAgain(problem string) bool {
	if la.choose != nil {
		return la.choose(problem, []string{"Choose another folder…"}) == 0
	}
	return la.confirm(problem + "\n\nChoose another folder?")
}

// lacks prints which of the server's map files the player's own copy does not have: games on those maps don't load
// on that copy. It checks only the maps' own files, which are the same in every copy: the files of Black Ops II's
// folder of them (zone/all/), as the server lists them, and the zones of another title's maps, which the server's
// answer has. The other files differ with a copy's language. It asks for no list of Black Ops III's files: the
// server's first one takes minutes to make.
func (la *launcher) lacks(ctx context.Context, srv *server, own string, zones []string) {
	t := la.title()
	maps := zones
	if t == titleT6 {
		list, err := srv.files(ctx, t)
		if err != nil {
			return
		}
		maps = nil
		for _, f := range list.Files {
			if strings.HasPrefix(f.Path, "zone/all/") {
				maps = append(maps, f.Path)
			}
		}
	}
	var lacks []string
	for _, path := range maps {
		if launcherapi.LocalPath(path) && !isFile(filepath.Join(own, filepath.FromSlash(path))) {
			lacks = append(lacks, filepath.Base(path))
		}
	}
	if len(lacks) == 0 {
		return
	}
	more := ""
	if len(lacks) > 6 {
		more = ", and " + plural(len(lacks)-6, "other")
		lacks = lacks[:6]
	}
	la.say("Your copy lacks files the server's has (%s%s): a map of a pack you don't have won't load.", strings.Join(lacks, ", "), more)
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}
