package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zombies/internal/launcherapi"
)

// A PC without DirectX's libraries gets the ones it lacks from the game's files, into Plutonium's bin, before the game
// starts, in a room and alone, and is asked nothing. The ones that Windows has are left to Windows, and the next start
// unpacks nothing. A library that is not Microsoft's is not placed, and a copy of the game without the packages starts
// all the same.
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
		tl.directX = []directXLibrary{{"one.dll", hashOf("one"), "One_x86.cab"}, {"two.dll", hashOf("two"), "Two_x86.cab"}}
		unpacked = nil
		tl.unpack = func(pack, name, dir string) error {
			unpacked = append(unpacked, name)
			return os.WriteFile(filepath.Join(dir, name), []byte(read(t, pack)), 0o644)
		}
		t.Cleanup(func() {
			if asked, picked, told := d.seen(); asked+picked+told != 0 {
				t.Errorf("the launcher asked %d questions, showed %d pickers and %d messages", asked, picked, told)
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

	tl, bin := launcherOf(map[string]string{"One_x86.cab": "another", "Two_x86.cab": "two"})
	run(tl, l.link())
	if isFile(filepath.Join(bin, "one.dll")) || !isFile(filepath.Join(bin, "two.dll")) ||
		!strings.Contains(tl.out.String(), "another one.dll than Microsoft's") {
		t.Errorf("a library that isn't Microsoft's was placed, or kept the next from being:\n%s", tl.out)
	}

	tl, bin = launcherOf(nil)
	run(tl, l.link())
	if len(unpacked) != 0 || isFile(filepath.Join(bin, "one.dll")) {
		t.Errorf("a copy without the packages: unpacked %q", unpacked)
	}

	tl, bin = launcherOf(good)
	tl.unpack = func(string, string, string) error { return errors.New("no") }
	run(tl, l.link())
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
