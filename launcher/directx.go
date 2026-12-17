package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"zombies/internal/launcherapi"
	"zombies/internal/plutonium"
)

// Plutonium and the games on it load three of Microsoft's libraries for DirectX that Windows comes without. Steam
// installs them with the games, and Plutonium's own launcher does too. A PC that got its game from a server, and never
// had another game that installed them, lacks them, and Plutonium then doesn't start: Windows says that a file is
// missing.
//
// The game's files have the libraries, in the packages that Microsoft's installer takes them from
// (redist/DirectX). That installer asks for an administrator. The launcher asks nothing: it unpacks the libraries
// that the PC lacks into Plutonium's folder bin, where the program is that loads them (plutonium.Bootstrapper). That
// is the one place of the launcher's reach where Plutonium looks for all three. A folder that PATH names is none: the
// games' d3dx9_43.dll is not looked for there.

// directXLibrary is one of the libraries: its file, the hash of its contents (launcherapi.HashOf), and the package
// that has it, in redist/DirectX of the game's folder. of is the title whose game loads it, or nil for a library that
// Plutonium loads itself, whatever it plays.
type directXLibrary struct {
	name, hash, pack string
	of               *title
}

// directXLibraries are the libraries, each the 32-bit one, as Plutonium and its games are.
var directXLibraries = []directXLibrary{
	{"d3dx9_43.dll", "0b28546be22c71834501f7d7185ede5d", "Jun2010_d3dx9_43_x86.cab", titleT5},
	{"D3DCompiler_43.dll", "2f23182ec6f4889397ac4bf03d625361", "Jun2010_D3DCompiler_43_x86.cab", nil},
	{"xinput1_3.dll", "8d540d484ea41e374fd0107d55d253f8", "APR2007_xinput_x86.cab", nil},
}

// directXSetup is the page of Microsoft's own installer of DirectX's libraries.
const directXSetup = "https://www.microsoft.com/download/details.aspx?id=35"

// haveDirectX makes sure that Plutonium finds DirectX's libraries, for the run's title and its game files in the
// folder dir. A run does so as it gets the PC ready, before the player can be ready in their room, and again as it
// starts a game, which may be from another folder by then.
//
// A library that Windows has, or that Plutonium's folder has from an earlier start, is left as it is. The others are
// unpacked from the game's files. A copy of the game that the player brought from elsewhere may lack the packages:
// the launcher then gets those of the server, where it sends the title's game files, and keeps nothing but the
// libraries. Where the server sends none, the game can't start, and haveDirectX returns an error that tells the player
// where to get DirectX, which the page shows. On a Mac, Wine has the libraries.
//
// srv is nil for a game with no server, and play is the server's last answer.
func (la *launcher) haveDirectX(ctx context.Context, srv *server, play *launcherapi.Play, dir string) error {
	t := la.title()
	if la.mac != "" || la.libraries == "" || dir == "" || !t.onPlutonium() {
		return nil
	}
	bin := filepath.Dir(filepath.Join(la.plutonium, filepath.FromSlash(plutonium.Bootstrapper)))
	var lacks []directXLibrary
	for _, lib := range la.directX {
		if lib.of != nil && lib.of != t || isFile(filepath.Join(la.libraries, lib.name)) ||
			isFile(filepath.Join(bin, lib.name)) ||
			lib.of == t && isFile(filepath.Join(dir, lib.name)) { // a game also loads its libraries from its folder
			continue
		}
		lacks = append(lacks, lib)
	}
	// place unpacks the libraries that are still lacking, each from the package that packOf names
	place := func(from string, packOf func(directXLibrary) string) {
		var still []directXLibrary
		for _, lib := range lacks {
			if err := la.placeDirectX(lib, packOf(lib), bin); err != nil {
				la.say("This PC lacks DirectX's %s, and it couldn't be unpacked from %s: %v", lib.name, from, err)
				still = append(still, lib)
				continue
			}
			la.say("This PC lacks DirectX's %s: the launcher gave Plutonium the one of %s.", lib.name, from)
		}
		lacks = still
	}
	place("the game's files", func(lib directXLibrary) string {
		return filepath.Join(dir, "redist", "DirectX", lib.pack)
	})
	if len(lacks) > 0 && srv != nil && play != nil && info(play, t).Downloads {
		tmp, err := os.MkdirTemp("", "zombies-directx-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		packs, err := la.getDirectX(ctx, srv, lacks, tmp)
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		} else if err != nil {
			la.say("The packages of DirectX's libraries couldn't be downloaded: %v", err)
		}
		place("the server's game files", func(lib directXLibrary) string { return packs[lib.pack] })
	}
	if len(lacks) == 0 {
		return nil
	}
	names := make([]string, len(lacks))
	for i, lib := range lacks {
		names[i] = lib.name
	}
	return fmt.Errorf("%s needs files of DirectX that this PC lacks (%s). Install DirectX from %s, then press Try again.",
		t.name, strings.Join(names, ", "), directXSetup)
}

// getDirectX downloads the packages of the libraries from the server's game files of the run's title, into the folder
// to, as it downloads the game's own: each is one of the programs that the launcher takes from a server. It returns
// where each package is, by its name.
func (la *launcher) getDirectX(ctx context.Context, srv *server, libraries []directXLibrary, to string) (map[string]string, error) {
	list, err := srv.files(ctx, la.title())
	if err != nil {
		return nil, err
	}
	packs := map[string]string{}
	only := &launcherapi.Files{Version: list.Version}
	for _, f := range list.Files {
		for _, lib := range libraries {
			if strings.EqualFold(f.Path, "redist/DirectX/"+lib.pack) {
				only.Files = append(only.Files, f)
				packs[lib.pack] = filepath.Join(to, filepath.FromSlash(f.Path))
			}
		}
	}
	_, err = la.sync(ctx, srv, to, only, nil, nil)
	return packs, err
}

// placeDirectX unpacks the library from its package, pack, into the folder bin. It places the library only when its
// contents are Microsoft's, by the hash that the launcher has built in: nothing else checks the player's own copy of
// the game.
func (la *launcher) placeDirectX(lib directXLibrary, pack, bin string) error {
	if !isFile(pack) {
		return errors.New("it has no " + lib.pack)
	}
	tmp, err := os.MkdirTemp("", "zombies-directx-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := la.unpack(pack, lib.name, tmp); err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(tmp, lib.name))
	if err != nil {
		return err
	}
	sum := launcherapi.NewHash()
	sum.Write(data)
	if got := launcherapi.HashOf(sum); got != lib.hash {
		return fmt.Errorf("%s has another %s than Microsoft's", filepath.Base(pack), lib.name)
	}
	return writeFile(filepath.Join(bin, lib.name), data)
}
