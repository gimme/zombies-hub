package main

import (
	"fmt"
	"os"
	"path/filepath"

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
// that has it, in redist/DirectX of the game's folder.
type directXLibrary struct{ name, hash, pack string }

// directXLibraries are the libraries, each the 32-bit one, as Plutonium and its games are: Black Ops loads the first,
// and Plutonium itself the others.
var directXLibraries = []directXLibrary{
	{"d3dx9_43.dll", "0b28546be22c71834501f7d7185ede5d", "Jun2010_d3dx9_43_x86.cab"},
	{"D3DCompiler_43.dll", "2f23182ec6f4889397ac4bf03d625361", "Jun2010_D3DCompiler_43_x86.cab"},
	{"xinput1_3.dll", "8d540d484ea41e374fd0107d55d253f8", "APR2007_xinput_x86.cab"},
}

// haveDirectX makes sure that Plutonium finds DirectX's libraries, before a game on it starts from the folder dir. A
// library that Windows has, or that Plutonium's folder has from an earlier start, is left as it is. The others are
// unpacked from the game's files. Where that fails, as with a copy of the game that has no redist folder, the launcher
// says so in its log and the game is started all the same: what it then says of the file is Windows' own.
//
// A library is placed only when its contents are Microsoft's, by the hash that the launcher has built in: the player's
// own copy of the game is checked by nothing else. On a Mac, Wine has the libraries.
func (la *launcher) haveDirectX(dir string) {
	if la.mac != "" || la.libraries == "" {
		return
	}
	bin := filepath.Dir(filepath.Join(la.plutonium, filepath.FromSlash(plutonium.Bootstrapper)))
	for _, lib := range la.directX {
		if isFile(filepath.Join(la.libraries, lib.name)) || isFile(filepath.Join(bin, lib.name)) {
			continue
		}
		if err := la.placeDirectX(lib, filepath.Join(dir, "redist", "DirectX", lib.pack), bin); err != nil {
			la.say("This PC lacks DirectX's %s, and it couldn't be unpacked from the game's files: %v", lib.name, err)
			continue
		}
		la.say("This PC lacks DirectX's %s: the launcher gave Plutonium the one of the game's files.", lib.name)
	}
}

// placeDirectX unpacks the library from its package, pack, into the folder bin.
func (la *launcher) placeDirectX(lib directXLibrary, pack, bin string) error {
	if _, err := os.Stat(pack); err != nil {
		return err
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
