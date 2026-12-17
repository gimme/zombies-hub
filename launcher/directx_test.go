package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"zombies/internal/launcherapi"
)

// A PC without DirectX's libraries gets the ones it lacks from the game's files, into Plutonium's bin, before the game
// starts, in a room and alone, and is asked nothing. The ones that Windows has are left to Windows, and the next start
// unpacks nothing. A library that is not Microsoft's is not placed.
func TestDirectX(t *testing.T) {
	l := newFakeServer(t)
	l.play = launcherapi.Play{Player: "Ann", Room: "ABCD",
		Game: &launcherapi.Game{Port: l.port(), Password: "pw", Name: "Ann"}}
	var unpacked []string
	// launcherOf is a launcher on a PC whose Windows has the libraries named, with a copy of the game whose packages
	// have the contents given
	launcherOf := func(packs map[string]string, has ...string) (tl *testLauncher, bin string) {
		tl = newTestLauncher(t, "")
		d := answer(tl, true)
		own := copyOf(t, filepath.Join(t.TempDir(), titleT6.folder))
		for pack, text := range packs {
			write(t, filepath.Join(own, "redist", "DirectX", pack), text)
		}
		tl.copies = func(*title) []string { return []string{own} }
		tl.libraries = t.TempDir()
		for _, name := range has {
			write(t, filepath.Join(tl.libraries, name), "Windows' own")
		}
		tl.directX = []directXLibrary{{"one.dll", hashOf("one"), "One_x86.cab", nil}, {"two.dll", hashOf("two"), "Two_x86.cab", titleT6},
			{"three.dll", hashOf("three"), "Three_x86.cab", titleT5}} // Black Ops' own, which Black Ops II needs not
		unpacked = nil
		tl.unpack = func(pack, name, dir string) error {
			unpacked = append(unpacked, name)
			return os.WriteFile(filepath.Join(dir, name), []byte(read(t, pack)), 0o644)
		}
		t.Cleanup(func() {
			if asked, picked, _ := d.seen(); asked+picked != 0 {
				t.Errorf("the launcher asked %d questions, and showed %d pickers", asked, picked)
			}
		})
		return tl, filepath.Join(tl.plutonium, "bin")
	}
	run := func(tl *testLauncher, link string) {
		t.Helper()
		tl.again("")
		if code := tl.run(context.Background(), []string{link}); code != 0 || len(tl.started) != 1 {
			t.Fatalf("%s: %d, started %+v\n%s", link, code, tl.started, tl.out)
		}
	}
	good := map[string]string{"One_x86.cab": "one", "Two_x86.cab": "two"}

	for _, link := range []string{l.link(), l.link() + "&solo=1&name=Ann"} {
		tl, bin := launcherOf(good, "two.dll")
		run(tl, link)
		if read(t, filepath.Join(bin, "one.dll")) != "one" || isFile(filepath.Join(bin, "two.dll")) {
			t.Errorf("%s: Plutonium's bin has not the library that Windows lacks, and that one alone", link)
		}
		run(tl, link)
		if len(unpacked) != 1 {
			t.Errorf("%s: unpacked %q in two starts", link, unpacked)
		}
	}

	// Where the player's copy has no package, or one whose library isn't Microsoft's, the launcher gets the package from
	// the server, and leaves the player's copy as it is. It takes a package only where it is the game's own.
	l.files = map[string]string{"Redist/DirectX/One_x86.cab": "one", "Redist/DirectX/Two_x86.cab": "two", "zone/all/zm_tomb.ff": "Origins"}
	l.play.Downloads = true
	tl, bin := launcherOf(map[string]string{"One_x86.cab": "another"})
	tl.programs[titleT6.id]["redist/directx/one_x86.cab"] = hashOf("one")
	tl.programs[titleT6.id]["redist/directx/two_x86.cab"] = hashOf("two")
	run(tl, l.link())
	if read(t, filepath.Join(bin, "one.dll")) != "one" || read(t, filepath.Join(bin, "two.dll")) != "two" ||
		isFile(filepath.Join(bin, "three.dll")) {
		t.Errorf("the server's packages:\n%s", tl.out)
	}
	if own := tl.copies(titleT6)[0]; read(t, filepath.Join(own, "redist", "DirectX", "One_x86.cab")) != "another" ||
		isFile(filepath.Join(own, "redist", "DirectX", "Two_x86.cab")) || isFile(filepath.Join(tl.home, "t6", "binkw32.dll")) {
		t.Error("the player's copy was changed, or the game downloaded")
	}
	if slices.ContainsFunc(l.calls(), func(c string) bool { return strings.Contains(c, "zm_tomb") }) {
		t.Errorf("more than the packages was downloaded: %q", l.calls())
	}

	// With none to get, no game starts: the player is told where to get DirectX. So it is before they can be ready, and
	// for a game alone, and where a package can't be unpacked. A library in the game's own folder is enough for a
	// library that the game loads, and not for Plutonium's.
	fails := func(what string, tl *testLauncher, link, lacks string) {
		t.Helper()
		tl.again("")
		tl.sent.mu.Lock()
		tl.sent.ready = 0 // this launcher's own calls: the server may yet hear a call of a launcher that ended before
		tl.sent.mu.Unlock()
		want := "Black Ops II needs files of DirectX that this PC lacks (" + lacks + "). Install DirectX from " + directXSetup
		if code := tl.run(context.Background(), []string{link}); code == 0 || len(tl.started) != 0 ||
			!strings.Contains(tl.out.String(), want) {
			t.Errorf("%s: %d, started %+v, and didn't say %q\n%s", what, code, tl.started, want, tl.out)
		}
		tl.sent.mu.Lock()
		defer tl.sent.mu.Unlock()
		if tl.sent.ready != 0 {
			t.Errorf("%s: the launcher said %d times that the PC is ready", what, tl.sent.ready)
		}
	}
	l.play.Downloads = false
	for _, link := range []string{l.link(), l.link() + "&solo=1&name=Ann"} {
		tl, _ = launcherOf(nil)
		fails("no packages", tl, link, "one.dll, two.dll")
	}
	tl, _ = launcherOf(nil)
	for _, name := range []string{"one.dll", "two.dll"} {
		write(t, filepath.Join(tl.copies(titleT6)[0], name), "the player's")
	}
	fails("libraries in the game's folder", tl, l.link(), "one.dll")
	tl, bin = launcherOf(good)
	tl.unpack = func(string, string, string) error { return errors.New("no") }
	fails("packages that can't be unpacked", tl, l.link(), "one.dll, two.dll")
	if isFile(filepath.Join(bin, "one.dll")) {
		t.Error("a package that can't be unpacked gave a library")
	}
}

// Each package that has a library is one of the programs that the launcher takes from a server, of both games on
// Plutonium: a download then has what a PC may lack.
func TestDirectXIsDownloaded(t *testing.T) {
	programs := ownPrograms()
	for _, lib := range directXLibraries {
		for _, of := range []*title{titleT5, titleT6} {
			if programs[of.id]["redist/directx/"+strings.ToLower(lib.pack)] == "" {
				t.Errorf("%s has no %s", of.name, lib.pack)
			}
		}
	}
}
