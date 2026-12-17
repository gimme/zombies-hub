package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// With FAKE_BO1_GAME set, the test binary is a stand-in for the game (fakeGame), which a test runs as its wine.
func TestMain(m *testing.M) {
	if mode := os.Getenv("FAKE_BO1_GAME"); mode != "" {
		fakeGame(mode)
		return
	}
	watchEvery = 50 * time.Millisecond // a second in the server: the tests wait on it
	plutoGap = 10 * time.Millisecond   // a tenth of a second in the server, well within watchEvery as there
	os.Exit(m.Run())
}

// fakeGame prints its pid and answers each packet on its UDP port (net_port on its command line), as the game does
// while it runs a map, until a console line "freeze" stops its answers; it carries on running, as a hung game does.
// A console line "print <text>" prints the text, as the game says something; it echoes each line, as the game does
// ("]<line>"). In mode "silent" it never answers. It prints who first asked, as "asked by <address>".
func fakeGame(mode string) {
	port := ""
	for i, arg := range os.Args[:len(os.Args)-1] {
		if arg == "net_port" {
			port = os.Args[i+1]
		}
	}
	if slices.Contains(os.Args, "t6zm") || slices.Contains(os.Args, "t5sp") {
		fakeT6(port)
		return
	}
	conn, err := net.ListenPacket("udp4", "127.0.0.1:"+port)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Printf("pid %d\n", os.Getpid())
	fmt.Printf("args: %s\n", strings.Join(os.Args[1:], " "))
	var frozen atomic.Bool
	frozen.Store(mode == "silent")
	go func() {
		for in := bufio.NewScanner(os.Stdin); in.Scan(); {
			fmt.Printf("]%s\n", in.Text())
			if text, ok := strings.CutPrefix(in.Text(), "print "); ok {
				fmt.Println(text)
			}
			switch in.Text() {
			case "freeze":
				frozen.Store(true)
			case "quit":
				os.Exit(0)
			}
		}
	}()
	buf := make([]byte, 2048)
	for asked := false; ; asked = true {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			os.Exit(1)
		}
		if !asked {
			fmt.Printf("asked by %s\n", from)
		}
		if !frozen.Load() {
			conn.WriteTo(buf[:n], from)
		}
	}
}

// A stand-in for wine: prints its command line, takes one console command, and ends with exit code 3.
const fakeWine = `#!/bin/sh
printf 'args: %s\n' "$*"
read line
printf 'got: %s\n' "$line"
exit 3
`

func newGame(t *testing.T, wine string) *game {
	root := t.TempDir()
	return &game{
		name: "TEST", wine: wine, dir: root, home: filepath.Join(root, "data", "game"),
		engine: &t5Engine{exe: "/bo1/BO1Zombies.exe", args: []string{"+map", "zombie_theater"}},
		logDir: filepath.Join(root, "data", "logs"), port: 0, output: os.Stdout,
	}
}

func (g *game) logs() []string {
	files, _ := filepath.Glob(filepath.Join(g.logDir, "game-*.log"))
	return files
}

func (g *game) running() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stdin != nil
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s", what)
		}
	}
}

// freePort is a UDP port no one listens on, for a stand-in game.
func freePort(t *testing.T) int {
	t.Helper()
	free, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer free.Close()
	return free.LocalAddr().(*net.UDPAddr).Port
}

func TestGameRunsAndLogsIt(t *testing.T) {
	wine := filepath.Join(t.TempDir(), "wine")
	writeFile(t, wine, fakeWine)
	os.Chmod(wine, 0o755)
	g := newGame(t, wine)
	var lines []string
	var mu sync.Mutex
	g.lines = func(line string) {
		mu.Lock()
		lines = append(lines, line)
		mu.Unlock()
	}
	// what an earlier game on its port saved
	stale := filepath.Join(g.home, "players", "config.cfg")
	writeFile(t, stale, "seta ai_corpseCount \"10\"\n")
	ended := make(chan string)
	go func() {
		state, err := g.runOnce(context.Background())
		ended <- exitReason(state, err)
	}()

	waitFor(t, "run", g.running)
	g.command("status")
	if why := <-ended; why != "exit code 3: fatal error" {
		t.Errorf("ended: %s", why)
	}
	logs := g.logs()
	if len(logs) != 1 || !strings.HasSuffix(logs[0], "-TEST.log") {
		t.Fatalf("log files: %v, want one named after the game", logs)
	}
	text, _ := os.ReadFile(logs[0])
	for _, want := range []string{`+set fs_h Z:` + strings.ReplaceAll(g.home, "/", `\`), "+map zombie_theater", "got: status"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("the log lacks %q:\n%s", want, text)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 2 || lines[1] != "got: status" {
		t.Errorf("its lines, as they came: %q", lines)
	}
	if st, err := os.Stat(g.home); err != nil || !st.IsDir() {
		t.Errorf("no game home: %v", err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("an earlier game's config is still in the game's home: %v", err)
	}
}

// A stand-in for wine whose game prints what a game does: lines as it loads and quits, lines that the server reads, and
// a problem that it repeats.
const chattyWine = `#!/bin/sh
echo "Loaded fastfile 'common_zombie' in 388ms (27ms waiting)"
echo "zombies_lobby: level"
for n in 1 2 3 4 5; do
	echo "Error: Ent 2$n at (1067.5, -5761.4, 129.0) failed to find path to goal at (1056.4, -5848.3, 129.1). Fail Count: $n / 9"
done
echo "Hitch warning: 2989 msec frame time"
echo "bo1_lobby: over 5"
echo "quitting..."
`

// The console's clients and the game's log file have all of a game's output. The server's log has the lines of it that
// the server reads and those that name a problem, the first three of a kind, or with -log-games all of it.
func TestGameOutputThatTheLogTakes(t *testing.T) {
	const all = 10
	for _, logAll := range []bool{false, true} {
		t.Run(map[bool]string{false: "what matters", true: "all"}[logAll], func(t *testing.T) {
			var logged, console, serverLog syncBuffer
			log.SetOutput(&logged)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			wine := filepath.Join(t.TempDir(), "wine")
			writeFile(t, wine, chattyWine)
			os.Chmod(wine, 0o755)
			g := newGame(t, wine)
			g.output, g.serverLog, g.logAll = prefixed{"[TEST] ", &console}, prefixed{"[TEST] ", &serverLog}, logAll
			if state, err := g.runOnce(context.Background()); exitReason(state, err) != "quit" {
				t.Fatalf("ended: %s", exitReason(state, err))
			}
			if got := strings.Count(console.String(), "\n"); got != all ||
				!strings.Contains(console.String(), "[TEST] Loaded fastfile 'common_zombie'") {
				t.Errorf("the console's clients got %d lines, not the game's %d:\n%s", got, all, console.String())
			}
			if logs := g.logs(); len(logs) != 1 {
				t.Fatalf("log files: %v", logs)
			} else if text, _ := os.ReadFile(logs[0]); strings.Count(string(text), "\n") != all {
				t.Errorf("the game's log file lacks lines of the game's %d:\n%s", all, text)
			}
			const note = "game TEST: further lines like the last one are omitted (see the game's log file)\n"
			if logAll {
				if got := serverLog.String(); got != console.String() {
					t.Errorf("the log took other lines than the game's:\n%s", got)
				}
				if strings.Contains(logged.String(), "are omitted") {
					t.Errorf("the log, which takes all lines, says that it takes no more of some:\n%s", logged.String())
				}
				return
			}
			want := "[TEST] zombies_lobby: level\n" +
				"[TEST] Error: Ent 21 at (1067.5, -5761.4, 129.0) failed to find path to goal at (1056.4, -5848.3, 129.1). Fail Count: 1 / 9\n" +
				"[TEST] Error: Ent 22 at (1067.5, -5761.4, 129.0) failed to find path to goal at (1056.4, -5848.3, 129.1). Fail Count: 2 / 9\n" +
				"[TEST] Error: Ent 23 at (1067.5, -5761.4, 129.0) failed to find path to goal at (1056.4, -5848.3, 129.1). Fail Count: 3 / 9\n" +
				"[TEST] Hitch warning: 2989 msec frame time\n" +
				"[TEST] bo1_lobby: over 5\n"
			if got := serverLog.String(); got != want {
				t.Errorf("the log took:\n%s\nwant:\n%s", got, want)
			}
			if got := strings.Count(logged.String(), note); got != 1 {
				t.Errorf("the log says %d times that it takes no more lines of a kind, want once:\n%s", got, logged.String())
			}
		})
	}
}

func TestGameLines(t *testing.T) {
	var picks gameLines
	for _, tc := range []struct {
		line       string
		take, last bool
	}{
		{"Loaded fastfile 'common_zombie' in 388ms (27ms waiting)", false, false},
		{`"ai_disableSpawn" is: "0" default: "0"`, false, false},
		{"0:Ann EXE_DISCONNECTED", false, false},
		{"bo1_lobby: stats 127.1.0.1:28960 10000 10000 0 0 1 0 0", true, false},
		{"zombies_lobby: mod startround 30", true, false},
		{"say: Ann: zombies_lobby: over 99", false, false}, // not a line of the server's script: it does not start one
		{"bo1_mod_grief: maps/_zombiemode.gsc: the meat not found, left as is", true, false},
		{"Refused 127.1.0.2:28960: a client of build (none: older), and this is build e0baa6a", true, false},
		{"******* script runtime error *******", true, false},
		{"BO1_HEADLESS ASSERT: src/game/g_spawn.cpp:12 (ent)", true, false},
		{"wine: Unhandled page fault on read access to 00000000 at address 0040A1B2 (thread 0024)", true, false},
		// what Plutonium's server of Black Ops II says of each game
		{`Could not load material "mc/mtl_weapon_m1911".`, false, false},
		{"ipak file not found: common_zm", false, false},
		{`Unable to find server function: "CodeCallback_RankUp" in "maps/mp/gametypes_zm/_rank"`, false, false},
		{`Waited 113 msec for missing asset "maps/mp/gametypes_zm/zcontainment.txt".`, false, false},
		{`Unknown command "t6zm"`, false, false},
		{"scr_xpscale cannot be modified", false, false},
		// of a kind: with other numbers, or other names in quotes
		{`Unknown command "kickall"`, true, false},
		{`Unknown command "say"`, true, false},
		{`Unknown command "status2"`, true, true},
		{`Unknown command "status3"`, false, false},
		{"Hitch warning: 2989 msec frame time", true, false},
		{"Hitch warning: 4143 msec frame time", true, false},
		{"Hitch warning: 512 msec frame time", true, true},
		{"Hitch warning: 77 msec frame time", false, false},
		{"Hitch warning: 2989 msec frame time", false, false},
	} {
		if take, last := picks.take(tc.line); take != tc.take || last != tc.last {
			t.Errorf("take(%q) = %v, %v, want %v, %v", tc.line, take, last, tc.take, tc.last)
		}
	}
	// problems of no more than lineShapes kinds
	picks = gameLines{}
	for i := range lineShapes + 5 {
		kind := strings.Repeat("x", i+1)
		if take, _ := picks.take("Error: no asset " + kind); take != (i < lineShapes) {
			t.Fatalf("problem line of kind %d: taken %v", i+1, take)
		}
	}
	if take, _ := picks.take("Error: no asset x"); !take {
		t.Error("a second line of a kind that the log took a line of, when it has lines of as many kinds as it takes")
	}
	// all of them
	picks = gameLines{all: true}
	for range 2 * sameLines {
		if take, last := picks.take("Hitch warning: 2989 msec frame time"); !take || last {
			t.Fatalf("a log that takes all lines: taken %v, the last of its kind %v", take, last)
		}
	}
	if take, _ := picks.take("Loaded fastfile 'common_zombie' in 388ms (27ms waiting)"); !take {
		t.Error("a log that takes all lines took no line of a game's loading")
	}
}

// The server's log has the time before each of its lines.
func TestStamped(t *testing.T) {
	var out bytes.Buffer
	w := stamped{&out}
	for _, text := range []string{"server: stopped\n", "server: two lines\nin one message\n"} {
		if n, err := w.Write([]byte(text)); n != len(text) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", text, n, err)
		}
	}
	line := regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{3} (.*)$`)
	var got []string
	for _, l := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		m := line.FindStringSubmatch(l)
		if m == nil {
			t.Fatalf("a line without the time before it: %q", l)
		}
		got = append(got, m[1])
	}
	if want := []string{"server: stopped", "server: two lines", "in one message"}; !slices.Equal(got, want) {
		t.Errorf("lines: %q, want %q", got, want)
	}
}

// syncBuffer collects the server's log.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestGameEnvLeavesOutTheServersSettings(t *testing.T) {
	env := gameEnv([]string{"HOME=/home/game", "ZOMBIES_DISCORD_CLIENT_SECRET=secret", "WINEPREFIX=/home/game/.wine",
		"ZOMBIES_MAP=zombie_theater"})
	if want := []string{"HOME=/home/game", "WINEPREFIX=/home/game/.wine"}; !slices.Equal(env, want) {
		t.Errorf("gameEnv = %q, want %q", env, want)
	}
}

func TestGameThatStopsAnsweringIsKilled(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		freeze     bool
	}{
		{name: "after an answer", mode: "answer", freeze: true},
		{name: "before any answer", mode: "silent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logged syncBuffer
			log.SetOutput(&logged)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			t.Setenv("FAKE_BO1_GAME", tc.mode)
			g := newGame(t, os.Args[0])
			g.port = freePort(t)
			g.startTimeout, g.quietTimeout = 12*watchEvery, 8*watchEvery
			if tc.freeze {
				g.startTimeout = time.Minute
			}
			ended := make(chan error, 1)
			go func() {
				_, err := g.runOnce(context.Background())
				ended <- err
			}()

			pid := 0
			waitFor(t, "a run", func() bool {
				logs := g.logs()
				if len(logs) == 0 {
					return false
				}
				text, _ := os.ReadFile(logs[0])
				m := regexp.MustCompile(`pid (\d+)`).FindSubmatch(text)
				if m != nil {
					pid, _ = strconv.Atoi(string(m[1]))
				}
				return m != nil && g.running()
			})
			if tc.freeze {
				time.Sleep(2 * watchEvery) // answers, so it runs on
				select {
				case err := <-ended:
					t.Fatalf("a game that answers ended: %v\n%s", err, logged.String())
				default:
				}
				// from the address the image's firewall lets the game answer (docker/entrypoint.sh)
				text, _ := os.ReadFile(g.logs()[0])
				if want := "asked by " + watchAddr(g.port).String() + "\n"; !strings.Contains(string(text), want) {
					t.Errorf("the game's log lacks %q:\n%s", want, text)
				}
				g.command("freeze")
			}
			var err error
			select {
			case err = <-ended:
			case <-time.After(10 * time.Second):
				t.Fatal("not killed")
			}
			if _, ok := errors.AsType[silence](err); !ok {
				t.Errorf("ended with %v, not for its silence", err)
			}
			if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Errorf("the game (pid %d) still runs: %v", pid, err)
			}
			if !regexp.MustCompile(`game TEST: warning: no answer for \S+; killing the game\n`).MatchString(logged.String()) {
				t.Errorf("the log does not say why it was killed:\n%s", logged.String())
			}
		})
	}
}

// lostQuit is an engine whose game misses the first request to quit, as a game does whose console dropped the
// packet (t7.go: watch). The requests after it reach the game's console.
type lostQuit struct {
	*t5Engine
	asked atomic.Int32
}

func (e *lostQuit) quit(g *game) bool {
	if e.asked.Add(1) > 1 {
		g.command("quit")
	}
	return true
}

// A game that misses the server's request to quit is asked again, and quits by its own command, at once. It is not
// left to run on until the runner's signal, which comes seconds later: a PC game whose end had played out loaded its
// map again in that time, with its players in it.
func TestGameIsAskedToQuitUntilItDoes(t *testing.T) {
	t.Setenv("FAKE_BO1_GAME", "answer")
	g := newGame(t, os.Args[0])
	g.port = freePort(t)
	e := &lostQuit{t5Engine: g.engine.(*t5Engine)}
	g.engine = e
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan string, 1)
	go func() { ended <- exitReason(g.runOnce(ctx)) }()
	waitFor(t, "a run", func() bool {
		logs := g.logs()
		if len(logs) == 0 {
			return false
		}
		text, _ := os.ReadFile(logs[0])
		return bytes.Contains(text, []byte("pid ")) && g.running()
	})
	began := time.Now()
	cancel()
	select {
	case how := <-ended:
		if how != "quit" {
			t.Errorf("the game ended as %q, and did not quit", how)
		}
	case <-time.After(2 * stopGrace):
		t.Fatal("the game still runs")
	}
	if took := time.Since(began); took >= stopGrace/2 {
		t.Errorf("the game quit after %v, as late as the runner's signal", took.Round(time.Millisecond))
	}
	if asked := e.asked.Load(); asked < 2 {
		t.Errorf("the game was asked to quit %d time(s), and missed the first", asked)
	}
}
