//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Windows' own expand.exe unpacks one file of a package, from and into folders with spaces and other letters in their
// names. The package is made here by Windows' makecab, compressed as Microsoft's packages are, with another file
// beside the library in it as they have.
func TestUnpack(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Zoë's games")
	library := string(make([]byte, 100_000)) + "the library"
	write(t, filepath.Join(dir, "some library.dll"), library)
	write(t, filepath.Join(dir, "other.inf"), "another file")
	for _, kind := range []string{"MSZIP", "LZX"} {
		write(t, filepath.Join(dir, "pack.ddf"), ".Set CabinetNameTemplate="+kind+".cab\r\n.Set DiskDirectoryTemplate=.\r\n"+
			".Set CompressionType="+kind+"\r\n.Set Cabinet=on\r\n.Set Compress=on\r\n\"other.inf\"\r\n\"some library.dll\"\r\n")
		pack := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "makecab.exe"), "/F", "pack.ddf")
		pack.Dir = dir
		if out, err := pack.CombinedOutput(); err != nil {
			t.Fatalf("makecab: %v\n%s", err, out)
		}
		to := filepath.Join(t.TempDir(), "into ë")
		if err := os.Mkdir(to, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := unpackCab(filepath.Join(dir, kind+".cab"), "some library.dll", to); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if read(t, filepath.Join(to, "some library.dll")) != library || isFile(filepath.Join(to, "other.inf")) {
			t.Errorf("%s: not the library, or more than it", kind)
		}
	}
	if dir := librariesDir(); !isFile(filepath.Join(dir, "kernel32.dll")) {
		t.Errorf("Windows' 32-bit libraries are not in %q", dir)
	}
}
