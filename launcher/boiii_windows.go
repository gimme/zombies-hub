package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// BOIII's console is a window of its own beside the game's (BOIII's src/client/component/console.cpp): a window of
// the class "BOIII WinConsole", with the line that a player types commands into as a child of it, an edit control
// with the id 0x65. The launcher types a line there as a player does: it sets the control's text, and sends it the
// Enter key. Unlike a console of Windows, which the game of Black Ops II has (process.join), such a window takes
// messages from any program of the same user.

var (
	enumWindows              = user32.NewProc("EnumWindows")
	getClassNameW            = user32.NewProc("GetClassNameW")
	getWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	getDlgItem               = user32.NewProc("GetDlgItem")
	sendMessageTimeoutW      = user32.NewProc("SendMessageTimeoutW")
)

// consoles finds BOIII's console window among the windows of some processes (consoleOf). Windows calls each back for
// every window, and Go makes such a function only so many times, so it is made once, and one search runs at a time.
var consoles struct {
	sync.Mutex
	each  uintptr
	pids  []uint32
	found windows.Handle
}

// consoleOf returns the console window of the BOIII that is one of the processes pids, or 0 when none has one.
func consoleOf(pids []uint32) windows.Handle {
	consoles.Lock()
	defer consoles.Unlock()
	if consoles.each == 0 {
		consoles.each = windows.NewCallback(func(wnd windows.Handle, _ uintptr) uintptr {
			var pid uint32
			getWindowThreadProcessID.Call(uintptr(wnd), uintptr(unsafe.Pointer(&pid)))
			of := false
			for _, id := range consoles.pids {
				of = of || id == pid
			}
			if !of {
				return 1
			}
			var class [64]uint16
			n, _, _ := getClassNameW.Call(uintptr(wnd), uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
			if windows.UTF16ToString(class[:n]) != boiiiConsoleClass {
				return 1
			}
			consoles.found = wnd
			return 0 // no more windows
		})
	}
	consoles.pids, consoles.found = pids, 0
	enumWindows.Call(consoles.each, 0)
	return consoles.found
}

const (
	boiiiConsoleClass = "BOIII WinConsole"
	boiiiConsoleInput = 0x65
	wmSetText         = 0x000C
	wmChar            = 0x0102
	smtoAbortIfHung   = 0x0002
)

// pids returns the ids of the processes of the job that has the program and the programs it started, or the
// program's own id alone when Windows gave it no job. BOIII starts itself again once it has replaced its program
// with a later build, so the game may be another process than the one the launcher started.
func (p *process) pids() []uint32 {
	if p.job != 0 {
		// JOBOBJECT_BASIC_PROCESS_ID_LIST: two counts, and then the ids, each the size of a pointer
		var list struct {
			assigned, listed uint32
			ids              [64]uintptr
		}
		const basicProcessIDList = 3
		if windows.QueryInformationJobObject(p.job, basicProcessIDList, uintptr(unsafe.Pointer(&list)),
			uint32(unsafe.Sizeof(list)), nil) == nil {
			ids := make([]uint32, 0, list.listed)
			for _, id := range list.ids[:min(int(list.listed), len(list.ids))] {
				ids = append(ids, uint32(id))
			}
			return ids
		}
	}
	return []uint32{p.pid}
}

// typeWindow types line into the console window of the BOIII that the program is, then Enter (the comment at the
// top).
func (p *process) typeWindow(line string) error {
	console := consoleOf(p.pids())
	if console == 0 {
		return errors.New("the game has no console window")
	}
	input, _, _ := getDlgItem.Call(uintptr(console), boiiiConsoleInput)
	if input == 0 {
		return errors.New("the game's console window has no line to type into")
	}
	text, err := windows.UTF16PtrFromString(line)
	if err != nil {
		return err
	}
	// A game that is busy takes the text when it gets to it, or not at all within the two seconds.
	var result uintptr
	if r, _, err := sendMessageTimeoutW.Call(input, wmSetText, 0, uintptr(unsafe.Pointer(text)), smtoAbortIfHung, 2000,
		uintptr(unsafe.Pointer(&result))); r == 0 {
		return fmt.Errorf("typing into the game's console: %w", err)
	}
	if r, _, err := postMessage.Call(input, wmChar, '\r', 0); r == 0 {
		return fmt.Errorf("typing into the game's console: %w", err)
	}
	return nil
}

// steamInstalled reports whether the PC has Steam, as BOIII looks for it before it starts a game: the folder that the
// registry names as Steam's has Steam's program.
func steamInstalled() bool {
	for _, dir := range regStrings(registry.LOCAL_MACHINE, `SOFTWARE\Valve\Steam`, "InstallPath") {
		if isFile(filepath.Join(dir, "steam.exe")) {
			return true
		}
	}
	return false
}

var getDesktopWindow = user32.NewProc("GetDesktopWindow")

// ownDesktop has Wine start the program that keeps a prefix's desktop (explorer.exe /desktop) now, as a child of
// this program. Wine starts it for the first program of a prefix that asks for the desktop's window, as that
// program's child. Where that was a game, the desktop's program was in the game's job (startProgram), and stayed
// there once the game was closed: the job then never was without a program, and the game passed for one that still
// ran (process.running). A launcher on a Mac asks as it starts, before any game. On Windows the call starts nothing.
func ownDesktop() { getDesktopWindow.Call() }

var (
	monitorFromPoint = user32.NewProc("MonitorFromPoint")
	getMonitorInfoW  = user32.NewProc("GetMonitorInfoW")
)

// wineStandIn is the name of the monitor that Wine gives a PC that has none: 1024 by 768, at the top left.
const wineStandIn = "WinDisc"

// screensKnown reports whether Windows has a real main screen: whether its primary monitor is another than Wine's
// stand-in for one (wineStandIn). A PC's always is. Wine on a Mac may have lost the Mac's main screen
// (wineKnowsScreens). Where Windows says nothing of its primary monitor, screensKnown reports true.
func screensKnown() bool {
	type monitorInfo struct { // MONITORINFOEXW
		size          uint32
		monitor, work [4]int32
		flags         uint32
		device        [32]uint16
	}
	const defaultToPrimary = 1
	// The point 0, 0, which a 64-bit program passes as one value. Wine's stand-in has no handle (0), and Wine tells
	// of it all the same.
	monitor, _, _ := monitorFromPoint.Call(0, defaultToPrimary)
	info := monitorInfo{}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := getMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return true
	}
	return windows.UTF16ToString(info.device[:]) != wineStandIn
}

// steamKey is the registry key of all users where Steam's installer says where Steam is, and BOIII reads it. Steam is
// a 32-bit program, so the key is among those of 32-bit programs.
const steamKey = `SOFTWARE\Valve\Steam`

// registerSteam writes Steam's folder into the registry, for a Steam that is in the folder where Valve's installer
// puts it, and that the registry doesn't name. The launcher does that in its Wine prefix on a Mac (installSteam),
// where the registry of all users is the prefix's own. On Windows that registry is the administrator's to write, and
// Steam's installer is run by one.
func registerSteam() error {
	dir := filepath.Join(os.Getenv("ProgramFiles(x86)"), "Steam")
	if !isFile(filepath.Join(dir, "steam.exe")) {
		return fmt.Errorf("no steam.exe in %s", dir)
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, steamKey, registry.SET_VALUE|registry.WOW64_32KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue("InstallPath", dir)
}

// Black Ops III asks Windows for its H.264 decoder as it starts (CLSID_CMSH264DecoderMFT). Where it gets none it
// shows a box, "Black Ops III requires installation of the Windows Media Feature Pack", and starts no game.
// plutonium-mac-aio builds its Wine without GStreamer and FFmpeg, so that Wine has no such decoder: Wine's own class
// for it is the GStreamer module's (h264Decoder), which is not registered there. The registry's TreatAs for that
// class has Windows hand out another class in its place: the video mixer of Wine's evr.dll, which is there in every
// Wine. It decodes nothing, and the game is content to have got it. The game then has to play no video (macFolder).
const (
	h264Decoder = `{1f1e273d-12c0-4b3a-8e9b-1933c2498aea}`
	evrMixer    = `{E474E05A-AB65-4F6A-827C-218B1BAAF31F}`
)

// standInDecoder registers the stand-in for the H.264 decoder (on), or takes it away, for the 64-bit programs of the
// Wine prefix that the launcher runs in on a Mac, which the game is one of. A Wine that decodes video is to have none: the
// stand-in would answer in the real decoder's place. A prefix that is as asked is left as it is.
func standInDecoder(on bool) error {
	const key = `Software\Classes\CLSID\` + h264Decoder + `\TreatAs`
	if !on {
		err := registry.DeleteKey(registry.LOCAL_MACHINE, key)
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE|registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	if has, _, err := k.GetStringValue(""); err == nil && strings.EqualFold(has, evrMixer) {
		return nil
	}
	return k.SetStringValue("", evrMixer)
}
