package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"zombies/internal/boiii"
	"zombies/internal/launcherapi"
)

// fakeMac stands in for the Wine prefix that the launcher runs in on a Mac: whether it has Steam, what installs it,
// and what was done about the stand-in for Windows' video decoder there.
type fakeMac struct {
	mu       sync.Mutex
	steam    bool     // the prefix has Steam
	installs []string // the installer's file, each time the launcher installed Steam
	standIns []bool   // each time the launcher set the stand-in for the video decoder: on, or off
	fail     error    // what installing Steam fails with, if set
}

// onMac makes tl a launcher that a Mac's script started, in a prefix that has no Steam yet. The Mac's Wine decodes
// no video, as plutonium-mac-aio's, unless a test gives the launcher Wine's module for it (fakeModule).
func onMac(tl *t7Launcher) *fakeMac {
	m := &fakeMac{}
	tl.mac = strconv.Itoa(macNeeds)
	tl.steam = func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.steam
	}
	tl.installSteam = func(_ context.Context, setup string) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.fail != nil {
			return m.fail
		}
		m.installs, m.steam = append(m.installs, setup), true
		return nil
	}
	tl.standIn = func(on bool) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.standIns = append(m.standIns, on)
		return nil
	}
	return m
}

func (m *fakeMac) said() (installs []string, standIns []bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.installs), slices.Clone(m.standIns)
}

// On a Mac a name of fewer than seven characters gets spaces up to seven, and a longer one stays as it is.
func TestMacName(t *testing.T) {
	for name, want := range map[string]string{"Ann": "Ann    ", "Gimmeh": "Gimmeh ", "Tester1": "Tester1", "": "       ",
		"A name of sixteen": "A name of sixteen"} {
		if got := macName(name); got != want {
			t.Errorf("the name of %q on a Mac: %q, not %q", name, got, want)
		}
	}
}

// Before a start on a Mac, the game's folder loses the file that a game closed with Wine left. Where the Mac's Wine
// decodes no video, the game's videos go out of the game's way. Where it does, they come back. The game's settings
// stay as they are.
func TestMacFolder(t *testing.T) {
	dir := t7Copy(t, t.TempDir())
	config := filepath.Join(dir, "boiii_players", "config.ini")
	ini := "FullScreenMode = \"1\" // 0 to 2\r\n"
	write(t, config, ini)
	// a folder with no videos: nothing to move
	if moved, err := macFolder(dir, false); moved || err != nil {
		t.Fatalf("a folder with no videos: moved %v, %v", moved, err)
	}
	write(t, filepath.Join(dir, boiiiStarting), "")
	write(t, filepath.Join(dir, "video", "zm_frontend_load.mkv"), "a film")
	if moved, err := macFolder(dir, false); !moved || err != nil {
		t.Fatalf("a folder with videos: moved %v, %v", moved, err)
	}
	if isFile(filepath.Join(dir, boiiiStarting)) || isFile(filepath.Join(dir, "video", "zm_frontend_load.mkv")) ||
		read(t, filepath.Join(dir, "video.off", "zm_frontend_load.mkv")) != "a film" {
		t.Error("the folder still has the game's file of its last run, or its videos where the game plays them")
	}
	// videos that came back, beside those of the start before
	write(t, filepath.Join(dir, "video", "zm_frontend_load.mkv"), "the film again")
	write(t, filepath.Join(dir, "video", "zm_zod_load.mkv"), "another film")
	if moved, err := macFolder(dir, false); !moved || err != nil {
		t.Fatalf("a folder whose videos came back: moved %v, %v", moved, err)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "video")); len(entries) != 0 {
		t.Errorf("the folder has %d videos where the game plays them", len(entries))
	}
	if read(t, filepath.Join(dir, "video.off", "zm_frontend_load.mkv")) != "the film again" ||
		read(t, filepath.Join(dir, "video.off", "zm_zod_load.mkv")) != "another film" {
		t.Error("the videos are not all out of the game's way")
	}
	if moved, err := macFolder(dir, false); moved || err != nil {
		t.Errorf("a folder that is ready: moved %v, %v", moved, err)
	}
	// a Wine that decodes video: the videos go back where the game plays them
	write(t, filepath.Join(dir, boiiiStarting), "")
	if moved, err := macFolder(dir, true); !moved || err != nil {
		t.Fatalf("the videos, for a Wine that decodes them: moved %v, %v", moved, err)
	}
	if isFile(filepath.Join(dir, boiiiStarting)) || read(t, filepath.Join(dir, "video", "zm_frontend_load.mkv")) != "the film again" ||
		read(t, filepath.Join(dir, "video", "zm_zod_load.mkv")) != "another film" {
		t.Error("the videos are not all back where the game plays them")
	}
	if _, err := os.Stat(filepath.Join(dir, "video.off")); err == nil {
		t.Error("the folder that the videos were in is still there")
	}
	if moved, err := macFolder(dir, true); moved || err != nil {
		t.Errorf("a folder whose videos are in their place: moved %v, %v", moved, err)
	}
	if got := read(t, config); got != ini {
		t.Errorf("the game's settings changed: %q", got)
	}
}

// On a Mac the launcher plays a Black Ops III room's game as on Windows, in the Wine prefix that it runs in. It
// installs Steam there itself, where the prefix has none. Where the Mac's Wine decodes no video, it takes none from
// the server, removes those of a download from before, and has a stand-in answer for the decoder. It starts BOIII
// with its console, under a name that BOIII takes there, and leaves the game's settings alone. A prefix that has
// Steam is left as it is. Once the Mac's Wine decodes video, the launcher downloads the videos again, and the
// stand-in goes.
func TestBoiiiOnAMac(t *testing.T) {
	l := newFakeServer(t)
	l.t7 = map[string]string{
		"BlackOps3.exe": "the game", "zone/zm_common.ff": "what every map loads", "zone/zm_factory.ff": "The Giant",
		"video/zm_factory_load.mkv": "The Giant's film", "video/bo3_global_logo.mkv": "the logos",
	}
	l.packs = map[string]string{"zone/zm_factory.ff": "zm_factory", "video/zm_factory_load.mkv": "zm_factory"}
	l.play = t7Play(l, "zone/zm_factory.ff", &launcherapi.Game{ID: "first", Port: l.port(), Password: "pw", Name: "Ann", Up: true})
	l.play.Titles[launcherapi.T7] = launcherapi.Title{Zones: t7Zones, Downloads: true}
	// a launcher on Windows downloads the game with its videos, as one on a Mac did before it left them out
	pc := newT7Launcher(t, "")
	if code := pc.runUntilSaid(t, l, l.download(), "zone/zm_factory.ff"); code != 0 {
		t.Fatalf("the download with the videos: %d\n%s", code, pc.out)
	}
	dir := filepath.Join(pc.home, "t7")
	if read(t, filepath.Join(dir, "video", "zm_factory_load.mkv")) != "The Giant's film" {
		t.Fatal("a launcher on Windows downloaded no video")
	}
	l.calls()
	// the game's last run on the Mac was closed with Wine
	write(t, filepath.Join(dir, boiiiStarting), "")
	config := filepath.Join(dir, "boiii_players", "config.ini")
	write(t, config, "FullScreenMode = \"1\" // 0 to 2\r\n")
	l.mu.Lock()
	l.t7["video/zm_tomb_load.mkv"] = "a film that the server has since"
	l.mu.Unlock()
	// runUntilJoined runs the link, and closes the game once the launcher has had it join the room's game
	runUntilJoined := func(tl *t7Launcher) int {
		t.Helper()
		done := make(chan int, 1)
		go func() { done <- tl.run(context.Background(), []string{l.link()}) }()
		eventually(t, "the game started, and was told to join the room's game", func() bool {
			g := tl.game(0)
			return g != nil && len(g.typed()) == 1 && l.said() == "zone/zm_factory.ff"
		})
		tl.game(0).open.Store(false) // the player closes the game
		select {
		case code := <-done:
			return code
		case <-time.After(5 * time.Second):
			t.Fatalf("the launcher did not end as its game was closed\n%s", tl.out)
			return -1
		}
	}
	// onThisMac is a launcher on the Mac that has the download, and the Mac's prefix
	onThisMac := func() (*t7Launcher, *fakeMac) {
		tl := newT7Launcher(t, "")
		tl.home, tl.boiii = pc.home, pc.boiii
		return tl, onMac(tl)
	}
	tl, mac := onThisMac()
	if code := runUntilJoined(tl); code != 0 {
		t.Fatalf("the run on a Mac: %d\n%s", code, tl.out)
	}
	for _, call := range l.calls() {
		if strings.HasPrefix(call, "GET /launcher/t7/files/") {
			t.Errorf("the launcher downloaded %s on a Mac", call)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "video")); len(entries) != 0 || isFile(filepath.Join(dir, boiiiStarting)) {
		t.Errorf("the game's folder has %d videos, or the file of the game's last run", len(entries))
	}
	if _, err := os.Stat(filepath.Join(dir, "video.off")); err == nil {
		t.Error("the videos that the launcher downloaded were kept, out of its record of the folder")
	}
	if got := read(t, config); got != "FullScreenMode = \"1\" // 0 to 2\r\n" {
		t.Errorf("the launcher changed the game's settings: %q", got)
	}
	if got := read(t, filepath.Join(dir, "boiii_players", "properties.json")); got != `{"playerName":"Ann    "}` {
		t.Errorf("BOIII's settings: %s", got)
	}
	// Steam was installed once, with the installer in the launcher's folder, and the decoder has its stand-in
	installs, standIns := mac.said()
	if !slices.Equal(installs, []string{filepath.Join(tl.home, "SteamSetup.exe")}) || !slices.Equal(standIns, []bool{true}) {
		t.Errorf("the launcher installed Steam with %q, and set the decoder's stand-in %v\n%s", installs, standIns, tl.out)
	}
	if !strings.Contains(tl.out.String(), "Installing Steam") {
		t.Errorf("what the launcher said of Steam:\n%s", tl.out)
	}
	// the game started as on Windows, but with BOIII's console asked for
	exe := filepath.Join(tl.boiii, boiii.Exe)
	if len(tl.started) != 1 || tl.started[0].exe != exe || tl.started[0].dir != dir ||
		!strings.HasPrefix(tl.started[0].line, `"`+exe+`" -launch -console +set net_port `) {
		t.Fatalf("the game's start: %+v", tl.started)
	}
	if typed := tl.game(0).typed(); !slices.Equal(typed, []string{`password pw;connect 127.0.0.1:` + strconv.Itoa(l.port())}) {
		t.Errorf("what the launcher typed into the game's console: %q", typed)
	}
	// a prefix that has Steam is left as it is. One that lost it since, as plutonium-mac-aio's own launcher takes it
	// out, is as the first run's: the launcher looks before each start
	again, mac := onThisMac()
	mac.steam = true
	if code := runUntilJoined(again); code != 0 {
		t.Fatalf("the next run on a Mac: %d\n%s", code, again.out)
	}
	if installs, _ := mac.said(); len(installs) != 0 || strings.Contains(again.out.String(), "Installing Steam") {
		t.Errorf("the launcher installed Steam in a prefix that has it: %q\n%s", installs, again.out)
	}
	// the launcher installs Wine's module that decodes video, from its release: it then takes the videos again, and
	// the stand-in away
	archive, sha := moduleArchive(t, "the Windows half", "the Mac half")
	var fetched atomic.Int32
	release := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetched.Add(1)
		w.Write(archive)
	}))
	t.Cleanup(release.Close)
	l.calls()
	videos, mac := onThisMac()
	mac.steam = true
	module, registered := fakeModule(t, videos.home)
	module.url, module.sha = release.URL+"/wine-videos.tar.gz", sha
	videos.module = module
	if code := runUntilJoined(videos); code != 0 {
		t.Fatalf("the run on a Mac whose Wine decodes video: %d\n%s", code, videos.out)
	}
	if fetched.Load() != 1 || !slices.Equal(*registered, []string{macModuleName}) || !module.works(sha) ||
		!strings.Contains(videos.out.String(), "Getting what Black Ops III's videos need on this Mac") {
		t.Errorf("the module: downloaded %d times, registered %q\n%s", fetched.Load(), *registered, videos.out)
	}
	var got []string
	for _, call := range l.calls() {
		if path, ok := strings.CutPrefix(call, "GET /launcher/t7/files/"); ok {
			got = append(got, path)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"video/bo3_global_logo.mkv", "video/zm_factory_load.mkv", "video/zm_tomb_load.mkv"}) {
		t.Errorf("downloaded on a Mac whose Wine decodes video: %q\n%s", got, videos.out)
	}
	if _, standIns := mac.said(); !slices.Equal(standIns, []bool{false}) {
		t.Errorf("the decoder's stand-in, where Wine has the decoder: %v", standIns)
	}
	if read(t, filepath.Join(dir, "video", "zm_factory_load.mkv")) != "The Giant's film" {
		t.Error("the game's folder has no videos, on a Mac whose Wine decodes them")
	}
	// the next run finds the module there, and downloads none
	next, mac := onThisMac()
	mac.steam, next.module = true, module
	if code := runUntilJoined(next); code != 0 {
		t.Fatalf("the run after the module's install: %d\n%s", code, next.out)
	}
	if _, standIns := mac.said(); fetched.Load() != 1 || !slices.Equal(standIns, []bool{false}) ||
		strings.Contains(next.out.String(), "Getting what Black Ops III's videos need") {
		t.Errorf("a run with the module installed: downloaded it %d times, stand-in %v\n%s", fetched.Load(), standIns, next.out)
	}
}

// Through a script older than it needs, the launcher starts no game on a Mac, and has the room show the line that
// installs the launcher again. Where Steam can't be installed in the Mac's prefix, it says so and starts nothing.
func TestBoiiiOnAMacFails(t *testing.T) {
	l := newFakeServer(t)
	l.play = t7Play(l, "zone/zm_factory.ff", &launcherapi.Game{ID: "first", Port: l.port(), Password: "pw", Name: "Ann", Up: true})
	own := t7Copy(t, filepath.Join(t.TempDir(), "Black Ops III"), "zm_factory")
	run := func(change func(tl *t7Launcher, mac *fakeMac)) *t7Launcher {
		t.Helper()
		tl := newT7Launcher(t, "")
		tl.copies = func(*title) []string { return []string{own} }
		change(tl, onMac(tl))
		if code := tl.run(context.Background(), []string{l.link()}); code == 0 || len(tl.started) != 0 {
			t.Errorf("the run: %d, started %+v\n%s", code, tl.started, tl.out)
		}
		return tl
	}
	tl := run(func(tl *t7Launcher, _ *fakeMac) { tl.mac = strconv.Itoa(macNeeds - 1) })
	if !strings.Contains(tl.out.String(), errSetup.Error()) || len(tl.updater.Asked()) != 0 {
		t.Errorf("with a script too old for the launcher:\n%s", tl.out)
	}
	tl = run(func(_ *t7Launcher, mac *fakeMac) { mac.fail = errors.New("Steam's installer couldn't be downloaded.") })
	if !strings.Contains(tl.out.String(), "couldn't be set up on this Mac: Steam's installer couldn't be downloaded.") {
		t.Errorf("where Steam can't be installed:\n%s", tl.out)
	}
	// an installer that ran, and left no Steam that BOIII would find
	tl = run(func(tl *t7Launcher, _ *fakeMac) { tl.installSteam = func(context.Context, string) error { return nil } })
	if !strings.Contains(tl.out.String(), "left no Steam") {
		t.Errorf("where the installer left no Steam:\n%s", tl.out)
	}
}

// moduleArchive returns an archive of Wine's GStreamer module, as launcher/mac-videos.sh makes it, with the two halves
// of the module that it is given ("" for none), and the archive's SHA-256.
func moduleArchive(t *testing.T, dll, so string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct{ name, text string }{{"./", ""}, {"./README", "Wine's GStreamer module"},
		{"./x86_64-windows/", ""}, {"./x86_64-windows/" + macModuleName, dll},
		{"./x86_64-unix/", ""}, {"./x86_64-unix/winegstreamer.so", so}} {
		h := &tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.text)), Typeflag: tar.TypeReg}
		if strings.HasSuffix(f.name, "/") {
			h.Typeflag, h.Mode = tar.TypeDir, 0o755
		} else if f.text == "" {
			continue
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(f.text))
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	gz.Close()
	return buf.Bytes(), sha256Hex(buf.Bytes())
}

// fakeModule is where Wine's GStreamer module goes on a Mac whose launcher's folder is home (macModule), with
// GStreamer's plugins there, as the script's setup makes them. Its regsvr32 notes each module that it registers.
func fakeModule(t *testing.T, home string) (m *macModule, registered *[]string) {
	t.Helper()
	var mu sync.Mutex
	names := &[]string{}
	m = &macModule{dir: filepath.Join(home, macVideosDir), plugins: filepath.Join(home, filepath.FromSlash(macPluginsDir)),
		system32: filepath.Join(t.TempDir(), "system32"),
		register: func(name string) error {
			mu.Lock()
			defer mu.Unlock()
			*names = append(*names, name)
			return nil
		}}
	write(t, filepath.Join(m.plugins, "libgstlibav.dylib"), "a link to a plugin of GStreamer's")
	return m, names
}

// Wine's GStreamer module goes into its folder on a Mac whole, with its copy in the prefix's system32, and
// registered there. An archive that is no module leaves the module before it in place. A module that can't be
// registered leaves none. Without the copy in system32, as in a new prefix, or without GStreamer's plugins, the module
// doesn't work.
func TestMacModule(t *testing.T) {
	m, registered := fakeModule(t, t.TempDir())
	copied := filepath.Join(m.system32, macModuleName)
	archive, sha := moduleArchive(t, "the Windows half", "the Mac half")
	if m.works("") {
		t.Fatal("a Mac without the module plays videos")
	}
	if err := m.install(archive, sha); err != nil {
		t.Fatal(err)
	}
	if !m.works(sha) || !m.works("") || m.works("another") {
		t.Errorf("the module installed: works %v, of any build %v, of another %v",
			m.works(sha), m.works(""), m.works("another"))
	}
	if read(t, filepath.Join(m.dir, "x86_64-windows", macModuleName)) != "the Windows half" ||
		read(t, filepath.Join(m.dir, "x86_64-unix", "winegstreamer.so")) != "the Mac half" ||
		read(t, copied) != "the Windows half" || !slices.Equal(*registered, []string{macModuleName}) {
		t.Errorf("the module's files, or its registration: %q", *registered)
	}
	if _, err := os.Stat(m.dir + ".new"); err == nil {
		t.Error("the module's new folder was left behind")
	}
	// archives that hold no module: the module before stays as it was
	noMac, _ := moduleArchive(t, "a Windows half", "")
	for what, bad := range map[string][]byte{"something else": []byte("no archive"), "a Windows half only": noMac} {
		if err := m.install(bad, "another"); err == nil || !m.works(sha) {
			t.Errorf("%s: %v, and the module before works: %v", what, err, m.works(sha))
		}
	}
	// a module that regsvr32 couldn't register: there is none
	m.register = func(string) error { return errors.New("regsvr32's error") }
	later, laterSHA := moduleArchive(t, "a later Windows half", "a later Mac half")
	if err := m.install(later, laterSHA); err == nil || m.works("") || isFile(copied) {
		t.Errorf("a module that couldn't be registered: %v, works %v", err, m.works(""))
	}
	// a new prefix, which has no copy of the module, and a Mac without GStreamer's plugins
	m.register = func(string) error { return nil }
	if err := m.install(archive, sha); err != nil {
		t.Fatal(err)
	}
	os.Remove(copied)
	if m.works("") {
		t.Error("the module works in a prefix that has no copy of it")
	}
	if err := m.install(archive, sha); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(m.plugins)
	if m.works("") {
		t.Error("the module works without GStreamer's plugins")
	}
}

// Before a start of Black Ops III on a Mac, the launcher installs the build of Wine's module for video that its
// release names, where the Mac has another or none. Where it can't, the game plays without videos, and the next start
// tries again.
func TestHaveVideos(t *testing.T) {
	archive, sha := moduleArchive(t, "the Windows half", "the Mac half")
	var fetched atomic.Int32
	serve := atomic.Value{}
	serve.Store(archive)
	release := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetched.Add(1)
		data := serve.Load().([]byte)
		if len(data) == 0 {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	}))
	t.Cleanup(release.Close)
	tl := newTestLauncher(t, "")
	tl.mac = strconv.Itoa(macNeeds)
	module, _ := fakeModule(t, tl.home)
	module.url, module.sha = release.URL+"/wine-videos.tar.gz", sha
	tl.module = module
	have := func(what string, videos bool, says string) {
		t.Helper()
		tl.out.Reset()
		tl.haveVideos(context.Background(), nil)
		if tl.macVideos != videos || !strings.Contains(tl.out.String(), says) {
			t.Errorf("%s: plays videos %v\n%s", what, tl.macVideos, tl.out)
		}
	}
	serve.Store([]byte{})
	have("the release can't be reached", false, "couldn't be installed")
	serve.Store([]byte("something else"))
	have("the release has another archive", false, "is not the build of it that this launcher names")
	serve.Store(archive)
	have("the release's module", true, "Getting what Black Ops III's videos need")
	fetched.Store(0)
	have("the module installed", true, "")
	if fetched.Load() != 0 {
		t.Error("the launcher downloaded the module that the Mac has")
	}
	// a later build that the release names: it takes the place of the one before
	later, laterSHA := moduleArchive(t, "a later Windows half", "a later Mac half")
	serve.Store(later)
	tl.module.sha = laterSHA
	have("a later build", true, "Getting what")
	if !module.works(laterSHA) {
		t.Error("the later build was not installed")
	}
	// a module that the Mac had stays where the release's can't be had
	serve.Store([]byte{})
	tl.module.sha = "the checksum of a build after that"
	have("a build that can't be had", true, "couldn't be installed")
	if !module.works(laterSHA) {
		t.Error("the module that the Mac had is gone")
	}
	// without GStreamer's plugins, nothing is installed
	os.RemoveAll(module.plugins)
	fetched.Store(0)
	have("no plugins", false, "GStreamer's plugins for them are not in")
	if fetched.Load() != 0 {
		t.Error("the launcher downloaded the module for a Wine without GStreamer's plugins")
	}
}
