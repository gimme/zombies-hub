package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"zombies/internal/plutonium"
)

// Two kinds of room have a game on Plutonium (https://plutonium.pw): a Black Ops II room (t6.go), and a Black Ops room
// whose host picked Plutonium over the browser (t5pluto.go). This file has what the two games share: the server's
// copy of Plutonium, the home that a game runs from, its command line, its console and its output. What differs is in
// the files of the two: the game's config and its script, and how its status lists a client. t6.go has at its top how
// the server runs Plutonium's server, which is true of both. What the rooms of every game on the players' own PCs
// share, also those of Black Ops III, is in pc.go.

// ---- Plutonium, the server's copy ----

// The server keeps one copy of Plutonium (plutonium.Copy, in -plutonium-dir), with the files of the games that it
// hosts there. It downloads the copy from Plutonium's updater and brings it up to date before a game (plutoHome), when
// no other game runs from the copy. The games only read the copy.

// bootstrapper is the program that starts a Plutonium game, as a path in the Plutonium folder.
const bootstrapper = plutonium.Bootstrapper

// plutoCopy is the server's copy of Plutonium, as the games share it. Every game runs from the copy: its home links
// to the copy's files (plutoHome). So the copy changes only while no game runs from it. An update replaces the files
// of the revision before, which a game that runs still loads from. The players' launchers also match the copy's
// revision (launcherPlay), and a Plutonium server turns away a client of another revision: the launcher of a player
// who comes back to a game that runs would bring their PC to a revision that the game is not of.
type plutoCopy struct {
	*plutonium.Copy
	mu   sync.Mutex   // held while a game comes to the copy (enter), so that one game at a time brings it up to date
	runs atomic.Int32 // the games that run from the copy now, each from its enter until its leave
}

// enter brings the server's copy of Plutonium up to date for the game, which is about to run from it (plutoHome). It
// leaves the copy as it is when another game runs from it now. The game then runs the revision that the other game
// has, and a later game brings the copy up to date, once none runs. The game leaves the copy when it has quit
// (leave).
func (t *plutoGame) enter(ctx context.Context) error {
	c := t.pluto
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.runs.Load() == 0 {
		if err := c.Update(ctx); err != nil {
			return err
		}
	}
	c.runs.Add(1)
	t.entered.Store(true)
	return nil
}

// leave is called once the game has quit. It does nothing for a game that never came to the copy: one that did not
// start.
func (t *plutoGame) leave() {
	if t.entered.Swap(false) {
		t.pluto.runs.Add(-1)
	}
}

// ---- a game on Plutonium ----

// plutoGame is what the engines (game.go) of the two games on Plutonium share: t6Game and t5PlutoGame embed it.
type plutoGame struct {
	pluto   *plutoCopy
	entered atomic.Bool // it runs from the server's copy of Plutonium (enter)
	mapName string      // the map's name in mapTitles
	players int         // how many players it waits for before round 1 (zombies_minplayers)
	// waits is how long the game waits for the other players once the first is in, before it starts without them
	// (connectTimeout). The server waits as long before it calls the game off (loadTimeout), so the server's deadline
	// comes first.
	waits    time.Duration
	size     int    // the most players it takes (sv_maxclients)
	password string // the password a client joins it with (g_password)
	rcon     string // its remote console's password, which only the server has
	// status is called with the clients that the game's status lists, each second that the game answers. A client is
	// listed by the address the game sees it at, which is a seat's address.
	status func([]pcClient)
	send   chan string // lines for its remote console (game.command)
	// updated is set once the server's copy of Plutonium is up to date for this game (plutoHome). Until then the
	// launchers are not sent the game (launcherPlay), because they match the revision of the server's copy. changed,
	// when set, is called then, to wake the launchers' calls.
	updated atomic.Bool
	changed func()
}

func newPlutoGame(pluto *plutoCopy, mapName string, players, size int, waits time.Duration, password string) plutoGame {
	return plutoGame{pluto: pluto, mapName: mapName, players: players, size: size, waits: waits, password: password,
		rcon: randomHex(16), send: make(chan string, 16)}
}

func (t *plutoGame) plutonium() *plutoGame { return t }

// plutonium returns what the game's engine shares with the other game on Plutonium, or nil for a game that does not
// run there.
func (g *game) plutonium() *plutoGame {
	if e, ok := g.engine.(interface{ plutonium() *plutoGame }); ok {
		return e.plutonium()
	}
	return nil
}

// plutoBegin has g, which is to be r's game on Plutonium, report to the room: what it prints, who is in it, and when
// the server's copy of Plutonium is up to date for it. The caller holds l.mu.
func (l *lobby) plutoBegin(r *room, rg *roomGame, g *game) {
	t := g.plutonium()
	g.lines = func(line string) { l.pcSaid(r, rg, line) }
	t.status = func(clients []pcClient) { l.pcStatus(r, rg, clients) }
	t.changed = func() {
		l.mu.Lock()
		l.change()
		l.mu.Unlock()
	}
}

// plutoDone is called once rg's game has quit: it no longer runs from the server's copy of Plutonium (title.done).
func plutoDone(rg *roomGame) {
	if rg == nil || rg.g == nil {
		return
	}
	if t := rg.g.plutonium(); t != nil {
		t.leave()
	}
}

// plutoDrop removes a player who left the room from the game (title.drop). A game on Plutonium keeps no character for
// them. plutoDrop kicks their client by its slot and ends their route, and the relay no longer lets their game in.
func (l *lobby) plutoDrop(rg *roomGame, s *seat) {
	if s.slot >= 0 {
		rg.g.command("clientkick " + strconv.Itoa(s.slot))
	}
	l.relay.end(s.local)
}

// plutoShowRoom adds what a room on Plutonium shows the player p of its game to rv (title.showRoom), and returns what
// p's own game needs to join it, or nil when p has no seat in a game.
func plutoShowRoom(r *room, p *player, rv *roomView) *pcView {
	rv.Password = r.password
	rv.Up = r.game != nil && !r.game.up.IsZero()
	// no one can join through a seat in a game that is ending
	s := r.seatOf(p)
	if s == nil || r.game.ending != "" || s.left {
		return nil
	}
	pv := &pcView{Up: rv.Up, Name: p.name}
	if pv.Up {
		pv.Password = r.game.g.plutonium().password
	}
	return pv
}

// plutoHome makes the game's home a Plutonium folder, which the game runs from. It first brings the server's copy of
// Plutonium up to date, unless another game runs from the copy (enter). Everything the game only reads is a link to
// that copy, so that a game that is taken over can change nothing that another game runs. The home's own files are
// those of own, among what Plutonium keeps of the game in storage/<of>: what the game writes (its logs, in main), and
// the configs and the script that the caller puts there. plutoHome returns the home's own storage/<of>.
func (g *game) plutoHome(ctx context.Context, t *plutoGame, of string, own []string) (storage string, err error) {
	if err := t.enter(ctx); err != nil {
		return "", err
	}
	if t.updated.Store(true); t.changed != nil {
		t.changed()
	}
	copyDir, err := filepath.Abs(t.pluto.Dir)
	if err != nil {
		return "", err
	}
	storage = filepath.Join(g.home, "storage", of)
	for _, dir := range []string{filepath.Dir(storage), storage} {
		if err := g.mkdir(dir); err != nil {
			return "", err
		}
	}
	for _, name := range []string{"bin", "games", "storage/demonware"} {
		name = filepath.FromSlash(name)
		if err := os.Symlink(filepath.Join(copyDir, name), filepath.Join(g.home, name)); err != nil {
			return "", err
		}
	}
	return storage, linkAll(filepath.Join(copyDir, "storage", of), storage, own)
}

// linkAll links each entry of the folder from in the folder to, but for those that own names.
func linkAll(from, to string, own []string) error {
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if slices.Contains(own, e.Name()) {
			continue
		}
		if err := os.Symlink(filepath.Join(from, e.Name()), filepath.Join(to, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// connectTimeout is the game's sv_connectTimeout, in seconds: how long it waits for the rest of its players once the
// first is in, before it starts without them. It is the server's own wait (waits), so that the game starts with
// everyone or the server calls it off. It is at least 90, what a T6 game has unless it is set, because the game also
// drops a client that loads for longer, and at most 1800, the most the game accepts.
func (t *plutoGame) connectTimeout() int { return min(max(int(t.waits.Seconds()), 90), 1800) }

// plutoArgs returns the game's command line after the wine command. Plutonium's bootstrapper, run from the game's
// home, starts the game's program (t6zm, t5sp) on the game files as a dedicated server in LAN mode. The game listens
// on its port, and only on the address g.ip when that is set (127.0.0.1 for a room's game). It reads its config,
// lobby.cfg, and starts the map that the config names.
func (g *game) plutoArgs(program string) []string {
	args := []string{filepath.FromSlash(bootstrapper), program, winePath(g.dir), "-dedicated", "-lan",
		"+set", "net_port", strconv.Itoa(g.port)}
	if g.ip != "" {
		args = append(args, "+set", "net_ip", g.ip)
	}
	return append(args, "+exec", "lobby.cfg", "+map_rotate")
}

// plutoConfig returns the start of the game's config (lobby.cfg), the settings that the two games share. They set how
// many players the game takes, how long it waits for them, and with what password they join. They give the remote
// console a password that only the server has. The remote console has no rate limit, because the server asks for the
// status each second, and its use is not printed (rcon_prints 0).
func (g *game) plutoConfig(t *plutoGame) string {
	return fmt.Sprintf(`// zombies-server's, for room %s
sv_maxclients %d
sv_connectTimeout %d
g_password "%s"
rcon_password "%s"
rcon_rate_limit 0
rcon_prints 0
sv_hostname "Room %s"
`, g.name, t.size, t.connectTimeout(), t.password, t.rcon, g.name)
}

// ---- its output and its console ----

// Plutonium's server prints in colour, and it prints its prompt before each line.
var (
	ansiCode       = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	plutoPrompt    = regexp.MustCompile(`^(Plutonium r\d+ > ?)+`)
	plutoStatusRow = regexp.MustCompile(`^\s*\d+\s+-?\d+\s`)
)

// plutoLine returns a line of the game's output as the log has it: the text without the colours and the prompt.
func plutoLine(line string) string {
	return strings.TrimSpace(plutoPrompt.ReplaceAllString(strings.TrimSpace(ansiCode.ReplaceAllString(line, "")), ""))
}

// say queues line for the game's remote console, which is its console (plutoWatch).
func (t *plutoGame) say(g *game, line string) {
	select {
	case t.send <- line:
	default:
		g.logf("remote console busy; %q was not sent", line)
	}
}

// quit sends the game its console's quit command, which notifies its clients first. On Ctrl+C, Plutonium's server
// ends at once without notifying its clients.
func (t *plutoGame) quit(g *game) bool {
	g.command("quit")
	return true
}

// plutoGap is the least time between two packets to the remote console of a game on Plutonium. The game takes one of
// them in each of its server's frames, which are 50 ms, and drops any other that came in the same one, whoever sent it
// and whatever it asks, with no rate limit set (plutoConfig). Without a gap, one command in forty came too soon after
// the server's own status, and was lost: a player who left their room was not kicked. Two frames leave room for one
// that takes longer. Tests lower it, as they do watchEvery.
var plutoGap = 100 * time.Millisecond

// plutoWatch is the watch (engine.watch) of a game on Plutonium, and also its console. Plutonium's server reads no
// console on stdin under Wine, so the server talks to the game's remote console (rconWatch). parse reads a line of the
// game's answer to the status command, which the two games write differently.
func (g *game) plutoWatch(t *plutoGame, parse func(string) (pcClient, bool, bool), done <-chan struct{},
	silent chan<- time.Duration) {
	g.rconWatch(rcon{password: t.rcon, send: t.send, status: t.status, parse: parse, gap: plutoGap}, done, silent)
}
