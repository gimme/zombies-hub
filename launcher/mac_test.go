package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"zombies/internal/launcherapi"
	"zombies/internal/plutonium"
	"zombies/internal/release"
)

// The Mac's script is of the version that the launcher needs at least, and gives the launcher its version. It names
// the folders that Wine looks for its modules in, where the launcher looks for the module that decodes video, and
// sets what that module needs.
//
// The script that the launcher has inside it is mac.sh, which it puts in place on a Mac (keepScript). A link with a
// setup behind the script gives the launcher a version that no launcher plays with.
func TestMacScript(t *testing.T) {
	data := macScript
	if file, err := os.ReadFile("mac.sh"); err != nil || !bytes.Equal(file, data) {
		t.Fatalf("the launcher's script is not mac.sh: %v", err)
	}
	if v := scriptVersion(data); v == 0 {
		t.Fatal("mac.sh has no mac_version")
	} else if v < macNeeds {
		t.Errorf("mac.sh is of version %d, and the launcher needs %d", v, macNeeds)
	}
	if !regexp.MustCompile(`\n        export `+macEnv+`=0\n`).Match(data) || !macOld("0") {
		t.Errorf("mac.sh gives no version below macNeeds to a launcher whose setup is behind it")
	}
	for _, line := range []string{
		"export " + macEnv + "=$mac_version",
		`export WINEDLLPATH="$engine/lib/wine/x86_64-windows:$engine/lib/wine/x86_64-unix:$videos"`,
		`export DYLD_FALLBACK_LIBRARY_PATH="$gst_lib:$HOME/lib:/usr/local/lib:/usr/lib"`,
		`export GST_PLUGIN_SYSTEM_PATH="$plugins/plugins" GST_REGISTRY="$plugins/registry.bin"`,
	} {
		if !bytes.Contains(data, []byte("\n    "+line+"\n")) {
			t.Errorf("mac.sh has no line %q, which the launcher goes by", line)
		}
	}
	// the status at which the script starts Wine anew, and what it tells the launcher that it runs then (cmd_link)
	for _, line := range []string{
		`[ "$status" = ` + strconv.Itoa(againStatus) + ` ] || return "$status"`,
		"export " + againEnv + "=1",
	} {
		if !bytes.Contains(data, []byte("\n        "+line+"\n")) {
			t.Errorf("mac.sh has no line %q, which the launcher goes by", line)
		}
	}
	// the folders of Wine's module for video and of GStreamer's plugins, which the launcher installs the module into
	// and looks for (boiii_mac.go: macModule)
	plugins := strings.TrimSuffix(macPluginsDir, "/plugins")
	for _, line := range []string{"videos=$home/" + macVideosDir, "plugins=$home/" + plugins} {
		if !bytes.Contains(data, []byte("\n"+line+"\n")) {
			t.Errorf("mac.sh has no line %q, which the launcher goes by", line)
		}
	}
	for mac, old := range map[string]bool{"": false, strconv.Itoa(macNeeds): false, strconv.Itoa(macNeeds + 1): false,
		strconv.Itoa(macNeeds - 1): true, "0": true, "two": true} {
		if macOld(mac) != old {
			t.Errorf("a script of version %q is too old: %v", mac, !old)
		}
	}
}

// A launcher that a Mac's script older than it needs started plays nothing. It reports that the player has to install
// it again, which the room shows, and ends, which it tells the server. A launcher that a script of the version it needs
// started plays.
func TestMacScriptTooOld(t *testing.T) {
	l := newFakeServer(t)
	l.play = launcherapi.Play{Player: "Ann", Room: "ABCD"}
	tl := newTestLauncher(t, "")
	tl.stays = true
	tl.mac = strconv.Itoa(macNeeds - 1)
	done := make(chan int, 1)
	go func() { done <- tl.run(context.Background(), []string{l.link()}) }()
	select {
	case code := <-done:
		if code != 1 {
			t.Errorf("the run of a launcher whose script is too old: %d\n%s", code, tl.out)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("a launcher whose script is too old did not end\n%s", tl.out)
	}
	l.mu.Lock()
	reports, asked := slices.Clone(l.reports), slices.Clone(l.asked)
	l.mu.Unlock()
	if len(reports) == 0 || !reports[len(reports)-1].Setup || reports[len(reports)-1].Failed != sentence(errSetup) {
		t.Errorf("what the launcher reported: %+v", reports)
	}
	if !slices.Contains(asked, "POST /launcher/stopped") || slices.Contains(asked, "GET /launcher/t6/files") {
		t.Errorf("what the launcher asked the server: %q", asked)
	}
	if isFile(filepath.Join(tl.plutonium, filepath.FromSlash(plutonium.Bootstrapper))) || len(tl.started) != 0 {
		t.Errorf("the launcher got Plutonium, or started %+v", tl.started)
	}
	// the script of the version it needs, after the player pasted the room's line into Terminal: the run gets
	// Plutonium, and goes on to the game files, which this PC lacks
	tl.again("")
	tl.stays = false
	tl.mac = strconv.Itoa(macNeeds)
	if code := tl.run(context.Background(), []string{l.link()}); code != 1 ||
		!bytes.Contains(tl.out.Bytes(), []byte("Getting Plutonium")) ||
		!bytes.Contains(tl.out.Bytes(), []byte("Couldn't find Black Ops II")) {
		t.Errorf("the run of a launcher whose script is of the version it needs: %d\n%s", code, tl.out)
	}
}

// On a Mac, a release of the launcher puts the script of its own release in place of the copy that the app runs, for
// the next link. That happens even in a run that ends because the script that started it is too old. The release
// leaves a copy of a later version, which came from a later release, and a dev build leaves the script it was
// installed with. A launcher that no script started, as on Windows, writes none.
func TestMacScriptKept(t *testing.T) {
	public, _, _ := release.NewKey()
	tl, installed, l := updatingLauncher(t, public, newFakeReleases(t)) // its releases have no later one
	write(t, installed, "the launcher, build 7")
	script := filepath.Join(tl.home, launcherapi.MacSetup)
	// run runs a link with copy as the script in the launcher's folder ("" for none), and returns the script that is
	// there after it
	run := func(what, copy string, code int) string {
		t.Helper()
		os.Remove(script)
		if copy != "" {
			write(t, script, copy)
		}
		tl.again("")
		if got := tl.run(context.Background(), []string{l.link()}); got != code {
			t.Fatalf("%s: the run: %d\n%s", what, got, tl.out)
		}
		data, _ := os.ReadFile(script)
		return string(data)
	}
	earlier := "#!/bin/bash\nmac_version=" + strconv.Itoa(macNeeds) + "\n# the release before\n"
	later := "#!/bin/bash\nmac_version=" + strconv.Itoa(scriptVersion(macScript)+1) + "\n# a later release\n"
	tl.mac = strconv.Itoa(macNeeds)
	if got := run("an earlier script", earlier, 0); got != string(macScript) {
		t.Errorf("an earlier script stayed: %q\n%s", got, tl.out)
	}
	if got := run("no script", "", 0); got != string(macScript) {
		t.Errorf("a folder without a script has %q", got)
	}
	if got := run("a later script", later, 0); got != later {
		t.Errorf("a later script was replaced: %q", got)
	}
	// started by a script older than the launcher needs: the run ends, for the player to run setup, with the
	// release's script in place already
	tl.mac = strconv.Itoa(macNeeds - 1)
	if got := run("a script too old", earlier, 1); got != string(macScript) || tl.mac != strconv.Itoa(macNeeds-1) {
		t.Errorf("a launcher whose script is too old left %q", got)
	}
	tl.mac = strconv.Itoa(macNeeds)
	tl.version = 0
	if got := run("a dev build", earlier, 0); got != earlier {
		t.Errorf("a dev build replaced the script it was installed with: %q", got)
	}
	tl.version, tl.mac = 7, ""
	if got := run("Windows", "", 0); got != "" {
		t.Errorf("a launcher on Windows wrote a script: %q", got)
	}
}
