package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Black Ops (t5) has two ways to play, and a room's host picks one for the room (room.plutonium): in the browser, on
// the engine (t5.go), which is what a room starts with, or on Plutonium, as Black Ops II is played (t6.go). On
// Plutonium the room's game is Plutonium's dedicated server in LAN mode, on the server's game files of Black Ops, and
// each player's own PC runs Plutonium on their own copy of the game. The launcher starts it, or the player joins by
// hand. The choice is the room's and not each player's: the engine and Plutonium do not speak the same protocol, so
// the players of a game are all on one or the other.
//
// The room is a room of Black Ops either way. It has the same maps and pictures, and its games set the same records on
// the same leaderboards, which tell the two apart nowhere. What Plutonium does not have, as against the engine:
//
//   - more than four players (t5PlutoPlayers).
//   - the mods of Black Ops (mods.go), which the engine implements. A room on Plutonium has none.
//   - the stats and the collectibles that the server keeps for its players from game to game (t5.go: keptOf).
//   - the download of the game's files (launcher.go: sending). The players have their own copy of the game.
//   - the character of a player who left the game. One who comes back spawns at a later round, as in a T6 game.
//
// Black Ops has its Zombies in the program of its campaign, so Plutonium's program for it is t5sp, and its scripts are
// the campaign's (maps/_utility.gsc and its neighbours), which have other names than Black Ops II's.

// t5PlutoPlayers is the most players that a game of Black Ops takes on Plutonium: the most its sv_maxclients can be.
const t5PlutoPlayers = 4

// t5PlutoTitle is the title (title.go) for Black Ops as a room plays it on Plutonium. It is not one of the server's
// titles (lobby.titles): a room's title is Black Ops, which has it (t5Title.plutonium), and the room plays it there
// (lobby.plays). Its id is that of Black Ops.
type t5PlutoTitle struct {
	// newGame makes the game for a room on the given port. The game waits for the given number of players.
	newGame func(code, mapName string, port, players int, password string) *game
	// pluto is the server's copy of Plutonium, which the T6 games run from too.
	pluto *plutoCopy
}

func (*t5PlutoTitle) id() string    { return t5 }
func (*t5PlutoTitle) label() string { return "Black Ops" }
func (*t5PlutoTitle) inPage() bool  { return false }

func (t *t5PlutoTitle) free(*lobby) error {
	if t.newGame == nil {
		return errors.New("The server doesn't have Black Ops.")
	}
	return nil
}

func (t *t5PlutoTitle) begin(l *lobby, r *room, rg *roomGame) *game {
	g := t.newGame(r.code, r.mapName, rg.port, len(rg.seats), r.password)
	l.plutoBegin(r, rg, g)
	return g
}

func (*t5PlutoTitle) done(_ *lobby, rg *roomGame) { plutoDone(rg) }

func (*t5PlutoTitle) drop(l *lobby, rg *roomGame, s *seat) { l.plutoDrop(rg, s) }

func (*t5PlutoTitle) late(l *lobby, r *room, rg *roomGame) { l.pcLate(r, rg) }

func (*t5PlutoTitle) lacks(l *lobby, p *player) bool { return l.pcLacks(p) }

func (*t5PlutoTitle) showMember(l *lobby, r *room, m *player, mv *memberView) {
	l.pcShowMember(r, m, mv)
}

func (*t5PlutoTitle) showRoom(l *lobby, r *room, p *player, rv *roomView) {
	rv.T5 = plutoShowRoom(r, p, rv)
}

// t5Zone returns the game file that a T5 map's zone is, by its path in the game's folder, with slashes: a copy of the
// game has the map when it has this file. It returns "" for a map that is none of T5's.
func t5Zone(mapName string) string {
	if m, ok := mapByName(mapName); ok && m.of == t5 {
		return "zone/Common/" + mapName + ".ff"
	}
	return ""
}

// ---- the game ----

// t5PlutoGame is the engine (game.go) of a room's game of Black Ops on Plutonium.
type t5PlutoGame struct{ plutoGame }

// t5PlutoOwn lists what the game's home has of its own in storage/t5 (plutoHome). raw has Plutonium's scripts for the
// game, which the server's script goes among.
var t5PlutoOwn = []string{"main", "players", "demos", "raw", "lobby.cfg"}

// t5PlutoScript is the server's script in a game of Black Ops on Plutonium. It prints what the server's script in a T6
// game does (t6.go: t6Script), for the server to read in the same way (pcSaid):
//
//	zombies_lobby: level                            the level's scripts run: the game has started
//	zombies_lobby: round 5                          a round begins
//	zombies_lobby: stats 0 4350 1200 31 12 1 0 2 0  a player's line of the scoreboard, by their client's slot: all the
//	                                                points they earned, the points left to spend, their kills,
//	                                                headshots, downs, revives and doors bought, and a 0 in place of a
//	                                                team. It is printed before "round" and "over".
//	zombies_lobby: left 1 2100 350 14 2 1 0 0 0     the same line of a player who has left the game, as they left
//	zombies_lobby: egg 0 0 1                        the map's easter egg is done, with no side (0), then the slots of
//	                                                the players in the game then
//	zombies_lobby: over 12                          game over, and the round it ended on
//	zombies_lobby: exit                             the game's end has played out (the words on the screen, then the
//	                                                view over the map). The game loads the map again a second and a
//	                                                half later.
//
// The records are the same as those of a game in the browser, so the script reports as the engine does
// (bo1-zombies/src/server_mp/sv_lobby_mp.cpp):
//
//   - A round is said as the level's round goes up (SV_Lobby_NewRound), and the first as the level starts its rounds.
//     Moon begins in No Man's Land, and puts its round back as its players leave there and come back: a round that the
//     game has had is not said again.
//   - A door counts for who pays for it (SV_Lobby_BlackBox): a door, debris, an airlock of Moon, and Call of the Dead's
//     stairs. The level takes the points with one function, whatever they buy (maps/_zombiemode_score.gsc:
//     minus_to_player_score), and its scripts for the doors tell no one else who paid. So the script counts a purchase
//     that is made at a door, at the door's price.
//   - The easter eggs are those that the leaderboards have (leaderboards.go: eggs). The level says three of them as it
//     credits them: "zombie_sidequest_completed", with Call of the Dead's, Shangri-La's or Moon's (maps/_zombiemode.gsc:
//     set_sidequest_completed). Ascension's level does not credit its own. The engine does as the level gives its
//     reward, 12.5 seconds after Gersh is freed, so the script does too, beside the function that waits for that
//     (maps/zombie_cosmodrome_eggs.gsc: wait_for_gersh_vox).
//
// The script also has round 1 wait for the room's players, which Plutonium does not do for this game as it does for
// Black Ops II: the level starts its rounds once everyone who has connected is in (maps/_load_common.gsc:
// all_players_connected), which the first player alone is. Plutonium's own script takes that function's place
// (scripts/sp/zm_spawn_fix.gsc), to go on without a player who takes longer than sv_connectTimeout. The server's script
// takes it again, with the number of the room's players besides (zombies_minplayers). Plutonium's server loads the
// scripts of a folder by name, and where two take the place of one function, the later one has it. So the server's is
// named to come after Plutonium's (t5PlutoScriptFile): with an earlier name, the first player in began round 1 alone.
//
// The line of a player who leaves is printed a frame later, as in a T6 game: what the game prints while it runs a
// command of its remote console, as the server's that kicks the player, is the command's answer, and not in the output
// that the server reads.
const t5PlutoScript = `// zombies-server's (server/t5pluto.go): the rounds, the scoreboard at each, the easter egg, game over,
// its end played out, and round 1's wait for the room's players
#include maps\_utility;
#include common_scripts\utility;

main()
{
	replaceFunc( getFunction( "maps/_load_common", "all_players_connected" ), ::lobby_all_connected, -1 );
	replaceFunc( getFunction( "maps/_zombiemode_score", "minus_to_player_score" ), ::lobby_pays, -1 );

	if ( getdvar( "mapname" ) == "zombie_cosmodrome" )
		replaceFunc( getFunction( "maps/zombie_cosmodrome_eggs", "wait_for_gersh_vox" ), ::lobby_gersh, -1 );
}

init()
{
	printf( "zombies_lobby: level" );
	OnPlayerDisconnect_Callback( ::lobby_disconnect );
	level thread lobby_rounds();
	level thread lobby_egg();
	level thread lobby_game_over();
}

// In place of the level's all_players_connected: waits for the room's players, or goes on without those who are not in
// sv_connectTimeout after the first is.
lobby_all_connected()
{
	until = 0;

	for ( ;; )
	{
		in = getnumconnectedplayers();

		if ( in > 0 && in >= getdvarint( "zombies_minplayers" ) && in >= getnumexpectedplayers() )
			break;

		if ( in == 0 )
			until = 0;
		else if ( until == 0 )
			until = gettime() + getdvarint( "sv_connectTimeout" ) * 1000;
		else if ( gettime() > until )
			break;

		wait 0.05;
	}

	flag_set( "all_players_connected" );
	setdvar( "all_players_are_connected", "1" );
}

lobby_number( value )
{
	if ( !isdefined( value ) )
		return 0;

	return value;
}

// One of the player's numbers that the level keeps from their first spawn on, or 0 before it.
lobby_stat( name )
{
	if ( !isdefined( self.stats ) )
		return 0;

	return lobby_number( self.stats[name] );
}

// The player's line of the scoreboard: "stats" while they are in the game, "left" as they leave it.
lobby_line( what )
{
	line = "zombies_lobby: " + what + " " + self getentitynumber();
	line = line + " " + lobby_number( self.score_total ) + " " + lobby_number( self.score );
	line = line + " " + self lobby_stat( "kills" ) + " " + self lobby_stat( "headshots" );
	line = line + " " + self lobby_stat( "downs" ) + " " + self lobby_stat( "revives" );
	return line + " " + lobby_number( self.lobby_doors ) + " 0";
}

lobby_stats()
{
	players = get_players();

	for ( i = 0; i < players.size; i++ )
		printf( players[i] lobby_line( "stats" ) );
}

// A player leaves the game, and has their numbers still.
lobby_disconnect()
{
	level thread lobby_left( self lobby_line( "left" ) );
}

// Prints the line of a player who leaves, a frame later: what the game prints as it kicks a player is not in its output.
lobby_left( line )
{
	wait 0.05;
	printf( line );
}

// In place of the level's minus_to_player_score, which it calls: counts a door that the player pays for.
lobby_pays( points )
{
	if ( isdefined( points ) && points > 0 && self lobby_at_door( points ) )
		self.lobby_doors = lobby_number( self.lobby_doors ) + 1;

	pays = getFunction( "maps/_zombiemode_score", "minus_to_player_score" );
	disableDetourOnce( pays );
	self [[ pays ]]( points );
}

// Whether the player is at a door of the price. A door is for sale as long as its trigger is there.
lobby_at_door( price )
{
	kinds = [];
	kinds[0] = "zombie_door";
	kinds[1] = "zombie_debris";
	kinds[2] = "zombie_airlock_buy";
	kinds[3] = "buyable_stairs";

	for ( i = 0; i < kinds.size; i++ )
	{
		doors = getentarray( kinds[i], "targetname" );

		for ( j = 0; j < doors.size; j++ )
		{
			if ( isdefined( doors[j].zombie_cost ) && doors[j].zombie_cost == price && self istouching( doors[j] ) )
				return true;
		}
	}

	return false;
}

lobby_rounds()
{
	level endon( "end_game" );
	flag_wait( "all_players_connected" );
	said = 0;

	for ( ;; )
	{
		if ( isdefined( level.round_number ) && level.round_number > said )
		{
			said = level.round_number;
			lobby_stats();
			printf( "zombies_lobby: round " + said );
		}

		wait 0.05;
	}
}

lobby_egg()
{
	level endon( "end_game" );
	level thread lobby_sidequest();
	level waittill( "lobby_egg" );
	line = "zombies_lobby: egg 0";
	players = get_players();

	for ( i = 0; i < players.size; i++ )
		line = line + " " + players[i] getentitynumber();

	printf( line );
}

lobby_sidequest()
{
	level endon( "end_game" );
	level waittill( "zombie_sidequest_completed" );
	level notify( "lobby_egg" );
}

// Beside Ascension's wait_for_gersh_vox, which it calls: the players' reward comes 12.5 seconds later.
lobby_gersh()
{
	waits = getFunction( "maps/zombie_cosmodrome_eggs", "wait_for_gersh_vox" );
	disableDetourOnce( waits );
	level thread [[ waits ]]();
	wait 12.5;
	level notify( "lobby_egg" );
}

lobby_game_over()
{
	// players who come and go before round 1 end no game
	flag_wait( "all_players_connected" );
	level waittill( "end_game" );
	lobby_stats();
	printf( "zombies_lobby: over " + lobby_number( level.round_number ) );
	level waittill( "stop_intermission" );
	printf( "zombies_lobby: exit" );
}
`

// t5PlutoScriptFile is the file name of the server's script among Plutonium's in raw/scripts/sp. Its place by name is
// what has it load after zm_spawn_fix.gsc (t5PlutoScript).
const t5PlutoScriptFile = "zz_lobby.gsc"

// prepare makes the game's home a Plutonium folder (plutoHome), with its config and the server's script
// (t5PlutoScript) in it. The game runs from its home.
//
// The config has the settings of any game on Plutonium (plutoConfig). sv_timeout is how long the game waits for a
// player whose game says nothing, as one does that takes long over its first pictures of a map. The game's own value is
// half of it.
func (t *t5PlutoGame) prepare(ctx context.Context, g *game) ([]string, string, func(string) string, error) {
	fail := func(err error) ([]string, string, func(string) string, error) { return nil, "", nil, err }
	if t5Zone(t.mapName) == "" {
		return fail(fmt.Errorf("%s is no T5 map", t.mapName))
	}
	storage, err := g.plutoHome(ctx, &t.plutoGame, t5, t5PlutoOwn)
	if err != nil {
		return fail(err)
	}
	// raw, raw/scripts and raw/scripts/sp are the home's own folders, each with links to what Plutonium has there
	from, to := filepath.Join(t.pluto.Dir, "storage", t5, "raw"), filepath.Join(storage, "raw")
	if from, err = filepath.Abs(from); err != nil {
		return fail(err)
	}
	for _, inner := range []string{"scripts", "sp", ""} {
		if err := g.mkdir(to); err != nil {
			return fail(err)
		}
		if err := linkAll(from, to, []string{inner}); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fail(err)
		}
		if inner != "" {
			from, to = filepath.Join(from, inner), filepath.Join(to, inner)
		}
	}
	if err := os.WriteFile(filepath.Join(to, t5PlutoScriptFile), []byte(t5PlutoScript), 0o644); err != nil {
		return fail(err)
	}
	cfg := g.plutoConfig(&t.plutoGame) + fmt.Sprintf(`set zombies_minplayers %d
sv_timeout 60
sv_maprotation "map %s"
`, t.players, t.mapName)
	// The config holds the passwords. Only the server and the game, which runs in the server's group, can read it.
	if err := os.WriteFile(filepath.Join(storage, "lobby.cfg"), []byte(cfg), 0o640); err != nil {
		return fail(err)
	}
	return g.plutoArgs("t5sp"), g.home, plutoLine, nil
}

// watch runs plutoWatch, which is also the game's console. It therefore runs even when the game has no timeouts.
func (t *t5PlutoGame) watch(g *game, done <-chan struct{}, silent chan<- time.Duration) {
	g.plutoWatch(&t.plutoGame, t5StatusLine, done, silent)
}

// t5StatusLine parses a line of the game's answer to the status command, as t6StatusLine does that of a T6 game. A
// client's row has no column for bots, its guid is shorter, and its name ends in the colour that the rest is in. It
// also takes the client's qport, and how long ago the game heard from it, in milliseconds (lastmsg), for a player who
// is back before the game has missed them (lobby.pcBack):
//
//	map: zombie_theater
//	num score ping guid   name            lastmsg address               qport rate
//	--- ----- ---- ------ --------------- ------- --------------------- ----- -----
//	  0   500   29  40225 Ann^7                 0 127.1.0.1:28960       -9631 25000
func t5StatusLine(line string) (c pcClient, client, status bool) {
	switch {
	case strings.HasPrefix(line, "map:"), strings.HasPrefix(line, "num score"), strings.HasPrefix(line, "--- ---"):
		return c, false, true
	case !plutoStatusRow.MatchString(line):
		return c, false, false
	}
	f := strings.Fields(line)
	if len(f) < 7 {
		return c, false, false
	}
	address, err := netip.ParseAddrPort(f[len(f)-3])
	if err != nil {
		return c, false, true // a bot's row, or a row with no address yet
	}
	c.slot, _ = strconv.Atoi(f[0])
	c.address, c.qport = address.String(), f[len(f)-2]
	if quiet, err := strconv.Atoi(f[len(f)-4]); err == nil {
		c.quiet = time.Duration(quiet) * time.Millisecond
	}
	if ping, err := strconv.Atoi(f[2]); err == nil && ping < 999 {
		c.in = true
	}
	if len(f) > 8 {
		c.name = strings.TrimSpace(strings.TrimSuffix(strings.Join(f[4:len(f)-4], " "), "^7"))
	}
	return c, true, true
}
