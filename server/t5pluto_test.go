package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"zombies/internal/launcherapi"
	"zombies/internal/plutonium"
)

// t5PlutoLobby is t6Lobby, whose server can host Black Ops on Plutonium too, from the same copy of Plutonium.
func t5PlutoLobby(t *testing.T) (*lobby, string) {
	t.Helper()
	l, target := t6Lobby(t)
	pluto := l.t6().pluto
	pluto.Needs = plutonium.Both
	root := t.TempDir()
	l.t5().plutonium = &t5PlutoTitle{pluto: pluto,
		newGame: func(code, mapName string, port, players int, password string) *game {
			return &game{name: code, wine: os.Args[0], dir: root, home: filepath.Join(root, "home", strconv.Itoa(port)),
				logDir: filepath.Join(root, "logs"), ip: "127.0.0.1", port: port, output: io.Discard,
				engine: &t5PlutoGame{newPlutoGame(pluto, mapName, players, l.sizeFor(mapName, true), l.loadTimeout,
					password)},
				startTimeout: time.Minute, quietTimeout: time.Minute}
		}}
	return l, target
}

func TestT5StatusLine(t *testing.T) {
	const row = "%3d %5d %4s %6s %-15s %7d %-21s %5d %5d"
	for _, tc := range []struct {
		line           string
		c              pcClient
		client, status bool
	}{
		{"map: zombie_theater", pcClient{}, false, true},
		{"num score ping guid   name            lastmsg address               qport rate", pcClient{}, false, true},
		{"--- ----- ---- ------ --------------- ------- --------------------- ----- -----", pcClient{}, false, true},
		// as Plutonium's server of revision 5369 printed them
		{"  0   500   29  40225 Ann^7                 100 127.0.0.1:28960       -9631 25000",
			pcClient{slot: 0, name: "Ann", address: "127.0.0.1:28960", in: true}, true, true},
		{"  0     0 CNCT  40225 Ann^7                2500 127.0.0.1:28960       -6713 25000",
			pcClient{slot: 0, name: "Ann", address: "127.0.0.1:28960", in: false}, true, true},
		{"  0   470  999  40225 Ann^7               27200 127.0.0.1:28960       -9631 25000",
			pcClient{slot: 0, name: "Ann", address: "127.0.0.1:28960", in: false}, true, true},
		{fmt.Sprintf(row, 2, -50, "48", "7", "Ann of Arc^7", 0, "127.1.0.4:28960", 12, 25000),
			pcClient{slot: 2, name: "Ann of Arc", address: "127.1.0.4:28960", in: true}, true, true},
		{"  0     0 ZMBI  40225 Ann^7                1200 127.0.0.1:28960       -9631 25000", pcClient{}, false, true}, // dropped
		{`"mapname" is: "zombie_theater^7" default: "^7"`, pcClient{}, false, false},
		{"", pcClient{}, false, false},
	} {
		if c, client, status := t5StatusLine(tc.line); c != tc.c || client != tc.client || status != tc.status {
			t.Errorf("%q: %+v, %v, %v", tc.line, c, client, status)
		}
	}
}

// The host of a room of Black Ops picks whether it plays in the browser, as a room starts, or on Plutonium: there it
// takes four players at most and has no mods, and the players have to be ready again. The room stays one of Black Ops.
// It has nothing to pick while its game runs, nor on a map of another game, and keeps the choice while it is on one.
func TestT5RoomPicksPlutonium(t *testing.T) {
	l, _ := t5PlutoLobby(t)
	l.roomSize = 6
	a, b := l.hello("", "Ann").Token, l.hello("", "Bob").Token
	do(l, a, "create", "map", "zombie_theater")
	do(l, b, "join", "room", l.viewOf(a).Room.Code)
	if v := l.viewOf(a).Room; v.Plutonium || !v.CanPlutonium || v.MaxSize != 6 {
		t.Fatalf("a new room of Black Ops: %+v", v)
	}
	do(l, a, "room", "size", "6")
	if err := setMods(l, a, "grief", "zombiecap=32"); err != "" {
		t.Fatal(err)
	}
	// a page has to have the map for a game in the browser, and not for one on Plutonium
	if !l.viewOf(a).Room.Members[1].Missing {
		t.Error("a page without the map does not miss it in the browser")
	}
	if err := do(l, b, "room", "plutonium", "true"); err != "Only the host picks the map." {
		t.Errorf("a player who is not the host picked Plutonium: %q", err)
	}
	if err := do(l, a, "room", "plutonium", "true"); err != "" {
		t.Fatal(err)
	}
	v := l.viewOf(b)
	if r := v.Room; !r.Plutonium || r.Of != t5 || r.Map != "zombie_theater" || r.Size != 4 || r.MaxSize != 4 ||
		len(r.Mods) != 0 || r.Members[1].Missing || r.Password == "" {
		t.Errorf("the room on Plutonium: %+v", r)
	}
	if len(v.Rooms) != 1 || !v.Rooms[0].Plutonium || v.Rooms[0].Of != t5 {
		t.Errorf("the list of rooms: %+v", v.Rooms)
	}
	if err := setMods(l, a, "zombiecap=32"); err != "Plutonium games can't have Zombie Cap." {
		t.Errorf("a room on Plutonium took a mod: %q", err)
	}
	if err := do(l, a, "room", "size", "5"); err != "Room size can't be 5." {
		t.Errorf("a room on Plutonium took five players: %q", err)
	}
	// what it plays on is another game than the players were ready for
	pagesOpen(l, a, b)
	do(l, b, "ready", "ready", "true")
	if !l.viewOf(b).You.Ready {
		t.Fatal("a player is not ready in a room on Plutonium, for which the page needs nothing")
	}
	do(l, a, "room", "map", "zombie_pentagon")
	do(l, b, "ready", "ready", "true")
	do(l, a, "room", "plutonium", "true") // as it is already: nothing changes
	if !l.viewOf(b).You.Ready {
		t.Error("a pick that changes nothing made a player unready")
	}
	do(l, a, "room", "plutonium", "false")
	if v := l.viewOf(b); v.You.Ready || v.Room.Plutonium || v.Room.MaxSize != 6 {
		t.Errorf("back in the browser: ready %v, %+v", v.You.Ready, v.Room)
	}
	// a room on another game's map has no such choice, and has the one it made once it is back
	do(l, a, "room", "plutonium", "true")
	do(l, a, "room", "map", "zm_standard_town")
	if v := l.viewOf(a).Room; v.Plutonium || v.CanPlutonium || v.Of != t6 {
		t.Errorf("the room on a map of Black Ops II: %+v", v)
	}
	if err := do(l, a, "room", "plutonium", "false"); err != "Black Ops II has no choice of what it plays on." {
		t.Errorf("a room of Black Ops II picked what it plays on: %q", err)
	}
	do(l, a, "room", "title", "t5")
	if v := l.viewOf(a).Room; !v.Plutonium || v.Of != t5 {
		t.Errorf("the room back on a map of Black Ops: %+v", v)
	}
}

// The lobby's Play local starts Black Ops on Plutonium for a player in no room. A launcher of such a player's, at
// Black Ops, is told of the game as one in a room is, the view has what it says of the PC, and the server takes the
// page's press of Launch game for it.
func TestT5PlutoniumOutsideARoom(t *testing.T) {
	l, _ := t5PlutoLobby(t)
	h := &web{lobby: l, certs: &certificates{}, publicPort: 4000}
	ann := l.hello("", "Ann")
	const theater = "zone/Common/zombie_theater.ff"
	rsp, body := asLauncher(h, http.MethodGet, "/launcher/play?of=t5&ready=1&game=1&has="+theater, ann.Key, "",
		launcherapi.VersionHeader, strconv.FormatInt(launcherapi.MinVersionOf(t5), 10))
	var play launcherapi.Play
	json.Unmarshal([]byte(body), &play)
	if rsp.StatusCode != http.StatusOK || play.Room != "" || play.Game != nil ||
		!slices.Contains(play.Titles[t5].Zones, theater) {
		t.Errorf("a launcher at Black Ops, of a player in no room: %s, %+v", rsp.Status, play)
	}
	if you := l.viewOf(ann.Token).You; you.LauncherOf != t5 || !you.LauncherReady || !you.LauncherGame ||
		!slices.Contains(you.LauncherMaps, "zombie_theater") {
		t.Errorf("the view of a player whose launcher is at Black Ops: %+v", you)
	}
	if err := do(l, ann.Token, "press", "solo", "true", "title", t5); err != "" {
		t.Errorf("a press of Launch game for Black Ops: %q", err)
	}
}

// A room with more players than Plutonium takes stays in the browser, and one that picked Plutonium does not go back to
// Black Ops from another game with them.
func TestT5PlutoniumTakesFourPlayers(t *testing.T) {
	l, _ := t5PlutoLobby(t)
	l.roomSize = 8
	var tokens []string
	for i := range 5 {
		tokens = append(tokens, l.hello("", "Player "+strconv.Itoa(i)).Token)
	}
	a := tokens[0]
	do(l, a, "create", "map", "zombie_theater")
	do(l, a, "room", "size", "8")
	for _, token := range tokens[1:] {
		do(l, token, "join", "room", l.viewOf(a).Room.Code)
	}
	const full = "The room has 5 players, and Plutonium takes 4."
	if err := do(l, a, "room", "plutonium", "true"); err != full || l.viewOf(a).Room.Plutonium {
		t.Errorf("a room of five went to Plutonium: %q", err)
	}
	do(l, tokens[4], "leave")
	if err := do(l, a, "room", "plutonium", "true"); err != "" {
		t.Fatal(err)
	}
	do(l, a, "room", "map", "zm_standard_town", "size", "8")
	do(l, tokens[4], "join", "room", l.viewOf(a).Room.Code)
	if err := do(l, a, "room", "map", "zombie_theater"); err != full || l.viewOf(a).Room.Of != t6 {
		t.Errorf("a room of five went back to Black Ops on Plutonium: %q", err)
	}
	// nor is there such a choice where a game needs more players than Plutonium takes
	l.minPlayers = 5
	do(l, a, "room", "size", "8")
	if l.canPlutonium("zombie_theater") {
		t.Error("a server whose games need five players offers Plutonium")
	}
}

// A room's game of Black Ops on Plutonium: Plutonium's server of that game, with the server's script beside
// Plutonium's own, which the players' own games join through the relay. Its rounds and its easter egg are records on
// the leaderboards of Black Ops, as those of a game in the browser are, and its report says nothing of where it was
// played. A player who leaves the room is kicked, and at game over the room is open again.
func TestT5PlutoniumRoom(t *testing.T) {
	l, target := t5PlutoLobby(t)
	l.maps = func() []string { return []string{"zombie_theater", "zombie_moon"} }
	a, b := l.hello("", "Ann").Token, l.hello("", "Bob").Token
	do(l, a, "create", "map", "zombie_moon")
	do(l, b, "join", "room", l.viewOf(a).Room.Code)
	do(l, a, "room", "plutonium", "true")
	pagesOpen(l, a, b)
	for _, token := range []string{a, b} {
		if err := do(l, token, "ready", "ready", "true"); err != "" {
			t.Fatal(err)
		}
	}
	v := waitView(t, l, a, "the server up", func(v view) bool { return v.Room.T5 != nil && v.Room.T5.Up })
	if v.Room.State != "loading" || v.Room.T5.Password != v.Room.Password || v.Room.T5.Name != "Ann" || v.Room.Join ||
		v.Room.T6 != nil || !v.Room.Up {
		t.Fatalf("the room as its game waits for its players: %+v, %+v", v.Room, v.Room.T5)
	}
	if err := do(l, a, "room", "plutonium", "false"); err != "What the room plays on can't change while in game." {
		t.Errorf("a room went to the browser as its game ran: %q", err)
	}
	// its home is a Plutonium folder: links to the server's copy, with the game's config, and the server's script after
	// Plutonium's own by name
	storage := filepath.Join(t6Home(l, a), "storage", "t5")
	cfg, _ := os.ReadFile(filepath.Join(storage, "lobby.cfg"))
	for _, line := range []string{`g_password "` + v.Room.Password + `"`, "sv_maxclients 4", "set zombies_minplayers 2",
		"sv_connectTimeout 300", `sv_maprotation "map zombie_moon"`} {
		if !strings.Contains(string(cfg), line+"\n") {
			t.Errorf("the game's config lacks %s:\n%s", line, cfg)
		}
	}
	for _, name := range []string{"zone/plutonium_ui.ff", "raw/a.txt", "raw/scripts/mp/b.gsc", "raw/scripts/sp/c.gsc",
		"raw/scripts/sp/" + t5PlutoScriptFile} {
		if !isFile(filepath.Join(storage, filepath.FromSlash(name))) {
			t.Errorf("the home has no %s", name)
		}
	}
	if st, err := os.Lstat(filepath.Join(storage, "raw", "scripts", "sp", "c.gsc")); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Errorf("Plutonium's script is not a link to the server's copy: %v, %v", st, err)
	}
	if isFile(filepath.Join(l.pluto().Dir, "storage", "t5", "raw", "scripts", "sp", t5PlutoScriptFile)) {
		t.Error("the server's script went into the server's copy of Plutonium")
	}

	pagesAt(l, "127.0.0.1", a, b)
	// the players' games join in the order of their places, each under its player's name
	join := func(name string) *net.UDPConn {
		game := windowsPlayer(t, target)
		t6Ask(game, name)
		if slot := t6Slot(game, 5*time.Second); slot < 0 {
			t.Fatalf("%s's game did not get in", name)
		}
		return game
	}
	annsGame, _ := join("Ann"), join("Bob")
	waitView(t, l, a, "both in", func(v view) bool { return v.Room.State == "playing" && v.Room.Members[1].InGame })
	if !udpSilent(annsGame, []byte("\xff\xff\xff\xffrcon x status")) {
		t.Error("a player's game reached the remote console")
	}
	annsGame.SetDeadline(time.Time{})
	say := func(line string) { annsGame.Write([]byte("\xff\xff\xff\xff" + line)) }
	say("round 4")
	say("egg")
	waitFor(t, "the records", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		p := l.playerOf(b)
		return len(p.rounds) == 1 && len(p.eggs) == 1
	})
	l.mu.Lock()
	rounds, eggs := l.playerOf(a).rounds, l.playerOf(a).eggs
	boards := l.leaderboards(l.playerOf(a))
	l.mu.Unlock()
	if len(rounds) != 1 || rounds[0].Map != "zombie_moon" || rounds[0].Round != 4 || rounds[0].Party != 2 ||
		len(eggs) != 1 || eggs[0].Map != "zombie_moon" {
		t.Errorf("Ann's records: %+v, %+v", rounds, eggs)
	}
	if len(boards.Titles) != 1 || boards.Titles[0].ID != t5 || len(boards.Titles[0].Rounds.All.Rows) != 2 {
		t.Errorf("the leaderboards: %+v", boards.Titles)
	}
	// a player who leaves the room leaves the game, and the rest play on
	do(l, b, "leave")
	waitView(t, l, a, "Bob kicked", func(v view) bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		rg := l.playerOf(a).room.game
		return rg != nil && rg.seats[1].slot < 0
	})
	say("over")
	v = waitView(t, l, a, "the room open again", func(v view) bool { return v.Room.State == "open" && v.Room.Result != nil })
	if r := v.Room.Result; r.Map != "zombie_moon" || r.Round != 7 || len(r.Players) != 2 || r.Players[0].Name != "Ann" ||
		!r.Players[1].Left || r.Players[1].LeftRound != 4 {
		t.Errorf("the room's result: %+v", r)
	}
	waitFor(t, "the game to quit", func() bool { return l.pluto().runs.Load() == 0 })
}

// Plutonium's server of Black Ops refuses a client from where it has one already. A player's game that asks to join
// again gets in all the same, and hears neither of the refusal nor of a kick, each of which it would show and then ask
// no more: when it is in, and goes on in the connection that it has; when it knows nothing of that connection; and
// when it crashed, and its player started it again, which the game has yet to miss.
func TestT5PlutoniumPlayerIsBack(t *testing.T) {
	l, target := t5PlutoLobby(t)
	a := l.hello("", "Ann").Token
	do(l, a, "create", "map", "zombie_theater")
	do(l, a, "room", "plutonium", "true")
	pagesOpen(l, a)
	do(l, a, "ready", "ready", "true")
	waitView(t, l, a, "the server up", func(v view) bool { return v.Room.T5 != nil && v.Room.T5.Up })
	pagesAt(l, "127.0.0.1", a)
	connect := []byte("\xff\xff\xff\xff" + `connect "\name\Ann\protocol\3141\qport\111"`)
	// what the game answers within the time, or "" for nothing
	answer := func(game *net.UDPConn, within time.Duration) string {
		game.SetReadDeadline(time.Now().Add(within))
		buf := make([]byte, 2048)
		n, err := game.Read(buf)
		if err != nil {
			return ""
		}
		return strings.TrimPrefix(string(buf[:n]), "\xff\xff\xff\xff")
	}
	in := func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.playerOf(a).room.game.seats[0].in
	}
	kicked := func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return !l.playerOf(a).room.game.seats[0].kicked.IsZero()
	}
	game := windowsPlayer(t, target)
	game.Write(connect)
	if got := answer(game, 5*time.Second); got != "connectResponse 0" {
		t.Fatalf("the player's game got %q", got)
	}
	waitFor(t, "the player to be in", in)

	// It asks again, and goes on in its connection, as a game does that was told to join twice: the game comes back with
	// what it sends there alone, and has dropped nothing.
	const moves = "\x05\x00\x00\x00 moves"
	game.Write(connect)
	time.Sleep(50 * time.Millisecond)
	game.Write([]byte(moves))
	if got := answer(game, 5*time.Second); got != moves {
		t.Errorf("a game that is in, and asked again, got %q", got)
	}
	if got := answer(game, backSettles+2500*time.Millisecond); got != "" || kicked() || !in() {
		t.Errorf("a game that is in, and asked again, then got %q; kicked %v, in %v", got, kicked(), in())
	}

	// It asks again, and sends nothing else: the game has a client that the player's game knows nothing of. Then
	// another run of it asks, from the same port, and from another.
	for _, what := range []string{"the same game", "another run of it"} {
		game.Write(connect)
		if got := answer(game, 8*time.Second); got != "connectResponse 0" {
			t.Errorf("%s got %q", what, got)
		}
		waitFor(t, "the player to be back", func() bool { return in() && !kicked() })
	}
	time.Sleep(pcRequiet + 100*time.Millisecond) // the relay gives another port the seat once the first is quiet
	again := windowsPlayer(t, target)
	again.Write(connect)
	if got := answer(again, 8*time.Second); got != "connectResponse 0" {
		t.Errorf("the game that the player started again, from another port, got %q", got)
	}
	waitFor(t, "the player to be back again", func() bool { return in() && !kicked() })
}

// The player's launcher hears that their game of Black Ops is on its way into the room's game from the first that the
// relay hears of it, and has it ask no more. It hears otherwise once the relay has heard nothing for a while, and of a
// game that was in and is out again, which is to join when its player asks.
func TestT5PlutoniumGameComes(t *testing.T) {
	l, target := t5PlutoLobby(t)
	ann := l.hello("", "Ann")
	a := ann.Token
	do(l, a, "create", "map", "zombie_theater")
	do(l, a, "room", "plutonium", "true")
	pagesOpen(l, a)
	do(l, a, "ready", "ready", "true")
	waitView(t, l, a, "the server up", func(v view) bool { return v.Room.T5 != nil && v.Room.T5.Up })
	pagesAt(l, "127.0.0.1", a)
	joining := func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		p := l.playerOf(a)
		return p.room.game.seats[0].slot >= 0 || l.pcComes(p.room.game, p.room.game.seats[0])
	}
	if joining() {
		t.Error("a game that has yet to come is on its way")
	}
	game := windowsPlayer(t, target)
	game.Write([]byte("\xff\xff\xff\xffgetinfo xxx"))
	waitFor(t, "the player's game to be on its way", joining)
	l.relay.mu.Lock()
	for _, rt := range l.relay.routes {
		rt.last.Store(time.Now().Add(-pcComing).UnixNano())
	}
	l.relay.mu.Unlock()
	if joining() {
		t.Error("a game that the relay has heard nothing of for a while is on its way")
	}
	game.Write([]byte("\xff\xff\xff\xff" + `connect "\name\Ann"`))
	waitFor(t, "the player to be in", joining)
	game.Write([]byte("\x05\x00\x00\x00 moves"))
	waitFor(t, "the relay to have seen the game take them", func() bool {
		taken, _, _ := l.relay.door(l.playerOf(a).room.game.seats[0].local)
		return taken
	})
	game.Write([]byte("\xff\xff\xff\xffleave"))
	waitFor(t, "a game that is out again to be on no way", func() bool { return !joining() })
}

// A launcher starts Black Ops in a room that plays it on Plutonium, from the version that does, and has nothing to do
// in one that plays it in the browser, which takes a launcher of any version that the server does.
func TestLauncherT5(t *testing.T) {
	l, _ := t5PlutoLobby(t)
	h := &web{lobby: l, certs: &certificates{}, publicPort: 4000}
	ann := l.hello("", "Ann")
	a := ann.Token
	fits := strconv.FormatInt(launcherapi.MinVersionOf(t5), 10)
	old := strconv.FormatInt(launcherapi.MinVersionOf(t5)-1, 10)
	asked := func(query, version string) (int, launcherapi.Play) {
		t.Helper()
		rsp, body := asLauncher(h, http.MethodGet, "/launcher/play"+query, ann.Key, "", launcherapi.VersionHeader, version)
		var play launcherapi.Play
		json.Unmarshal([]byte(body), &play)
		return rsp.StatusCode, play
	}
	const theater = "zone/Common/zombie_theater.ff"
	do(l, a, "create", "map", "zombie_theater")
	status, play := asked("", old)
	if status != http.StatusOK || play.Room != "" || play.Of != "" || !slices.Equal(play.Titles[t5].Zones, []string{theater}) {
		t.Errorf("an older launcher, in a room in the browser: %d, %+v", status, play)
	}
	do(l, a, "room", "plutonium", "true")
	if status, _ := asked("", old); status != http.StatusUpgradeRequired || !l.viewOf(a).You.LauncherOld {
		t.Errorf("an older launcher, in a room on Plutonium: %d", status)
	}
	status, play = asked("?of=t5&ready=1&has=", fits)
	if status != http.StatusOK || play.Of != t5 || play.Needs != theater || play.Room == "" {
		t.Errorf("a launcher, in a room on Plutonium: %d, %+v", status, play)
	}
	if v := l.viewOf(a); !v.Room.Members[0].Missing || !v.You.LauncherReady {
		t.Errorf("the room of a player whose copy lacks its map: %+v, %+v", v.Room.Members[0], v.You)
	}
	// the room's game goes to the launcher once the server's copy of Plutonium is up to date for it, of the revision
	// that the player's copy has to have
	const ready = "?of=t5&ready=1&has=" + theater
	asked(ready, fits)
	pagesOpen(l, a)
	if err := do(l, a, "ready", "ready", "true"); err != "" {
		t.Fatal(err)
	}
	waitFor(t, "the launcher has the room's game", func() bool {
		_, play = asked(ready, fits)
		return play.Game != nil && play.Game.Up
	})
	if play.Game.Name != "Ann" || play.Game.Password != l.viewOf(a).Room.Password || play.Titles[t5].Plutonium != 1 {
		t.Errorf("the room's game, to the launcher: %+v, %+v", play.Game, play.Titles)
	}
}

// A server that sends its game files sends a launcher Black Ops too, whole, and the lobby's view says so, with the
// size once the files are listed. The campaign's and the multiplayer's files stay on the server.
func TestLauncherDownloadsT5(t *testing.T) {
	l, _ := t5PlutoLobby(t)
	dir := t.TempDir()
	files := map[string]string{"zone/Common/common_zombie.ff": "what the maps share", "zone/Common/zombie_theater.ff": "Kino",
		"binkw32.dll": "bink", "main/iw_00.iwd": "an archive"}
	for path, text := range files {
		writeFile(t, filepath.Join(dir, filepath.FromSlash(path)), text)
	}
	for _, path := range []string{"BlackOps.exe", "zone/Common/cuba.ff", "zone/Common/mp_nuked.ff"} {
		writeFile(t, filepath.Join(dir, filepath.FromSlash(path)), "not sent")
	}
	h := &web{lobby: l, t5Send: dir, downloads: true, pace: &pacer{}}
	l.sends = h.sentPacks
	ann := l.hello("", "Ann")
	get := func(path string) (*http.Response, string) {
		return asLauncher(h, http.MethodGet, "/launcher/t5/files"+path, ann.Key, "", launcherapi.VersionHeader,
			strconv.FormatInt(launcherapi.MinVersionOf(t5), 10))
	}
	do(l, ann.Token, "create", "map", "zombie_theater")
	do(l, ann.Token, "room", "plutonium", "true")
	rsp, body := get("")
	var list launcherapi.Files
	if err := json.Unmarshal([]byte(body), &list); err != nil || rsp.StatusCode != http.StatusOK || len(list.Files) != len(files) {
		t.Fatalf("the list: %s, %s (%v)", rsp.Status, body, err)
	}
	var bytes int64
	for _, f := range list.Files {
		if got, ok := files[f.Path]; !ok || f.Size != int64(len(got)) || f.Pack != "" {
			t.Errorf("listed: %+v", f)
		}
		if _, got := get("/" + f.Path); got != files[f.Path] {
			t.Errorf("%s: %q", f.Path, got)
		}
		bytes += f.Size
	}
	if rsp, _ := get("/BlackOps.exe"); rsp.StatusCode != http.StatusNotFound {
		t.Errorf("a file that is not listed: %s", rsp.Status)
	}
	sent := false
	for _, v := range l.viewOf(ann.Token).Titles {
		sent = sent || v.ID == t5 && v.Downloads && v.Bytes == bytes
	}
	if !sent {
		t.Errorf("the lobby's view: %+v, not a download of %d bytes", l.viewOf(ann.Token).Titles, bytes)
	}
	h.t5Send = "" // an install that lacks what the game on Plutonium needs (t5Sendable)
	if rsp, _ := get(""); rsp.StatusCode != http.StatusForbidden {
		t.Errorf("from a server with none to send: %s", rsp.Status)
	}
}
