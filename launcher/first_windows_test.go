//go:build windows

package main

import (
	"testing"
	"unsafe"
)

// Windows tells the mode of the PC's main screen, which a game's first settings are for: a size that a game can draw
// at. The launcher asks with Windows' own record of a mode, which is 220 bytes: Windows takes no other size of it for
// what the launcher reads.
func TestMainScreen(t *testing.T) {
	if size := unsafe.Sizeof(displayMode{}); size != 220 {
		t.Errorf("a display's mode is %d bytes here, and 220 in Windows", size)
	}
	width, height, hertz := mainScreen()
	if width == 0 && height == 0 {
		t.Skip("Windows says nothing of a main screen here")
	}
	if width < 640 || height < 480 || width > 20000 || height > 20000 || hertz < 0 || hertz > 1000 {
		t.Errorf("the main screen: %d by %d, at %d Hz", width, height, hertz)
	}
	t.Logf("the main screen: %d by %d, at %d Hz", width, height, hertz)
}
