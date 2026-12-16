package main

import (
	"cmp"
	"encoding/json"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

// The leaderboards (GET /lobby/leaderboards), which the page shows. For each map there is a board of the highest
// rounds, and a board of the players who have finished the map's easter egg, among the games of the server's rooms.
// Each board has a category for each size of party: a duo, a squad of three or four, and a big squad of five up to the
// rooms' size (-max-players, at most 8). A server whose rooms hold 4 has no big squads. A record keeps the party's
// exact size, in case a squad of three and a squad of four, or the sizes of a big squad, are ever ranked apart.
//
// There are also two boards of all the maps (allBoard). They take a player's best on each map with a party of any of
// those sizes. One board has the sum of the player's highest rounds, and the other the sum of their times through the
// easter eggs. Each row has the records that it is the sum of. The player who asks also gets their own row, which the
// page shows as a card of the maps.
//
// The boards are by title (title.go): each title that the server hosts has its own, of its own maps, because a sum of
// a player's bests is over the maps of one title. A title has boards of easter eggs where the server has a map of it
// with one. A T6 map has one in its classic mode alone: its main quest (t6.go: t6Script).
//
// The level stores a player's best round on a map as one number for all sizes of party (<map>_highestwave), which
// can't hold both a duo's best and a squad's. So the server keeps its own records (record). It records a round when
// the round begins, so the round counts however the game ends. Each record names the game that set it. The database
// keeps every game's report (gameResult). The lobby has a report for as long as a record names it (keepGame), for the
// page to show. A game with mods (mods.go) counts like any other, and its report names the mods. The one mod that
// does not count is Starting Round: a game that starts past round 1 gives its players that round and its points, so
// it sets no records, of rounds or of an easter egg, and the database keeps no report of it (room.records).
//
// The records are made from the games, and the database keeps none of them. A game's report has the round that each
// of its players reached, also of a player who left before its end (gameLine), and each player's easter egg as an
// event of the game (gameEvent). A player's record is the best of those over the games of a map and size of party
// (keep). The lobby has the players' records as its games set them (keepRound, keepEgg), and a server that starts
// makes them again from the games in the database (store.go: load), which gives the same.
//
// The maps on which the players play against each other (title.go: mapEntry.versus), T6's maps of Grief and Turned,
// have no boards. Their games are won, not survived: a round of Grief is how long both teams lasted, and Turned
// counts no rounds. Their games set no records, and the database keeps no report of them.
//
// A game's report has every player who was in it, also those who left before its end, after the others (withPlayers).
// The game reports the stats that a player leaves with (leaves).

// boardRows is how many players a board lists at most.
const boardRows = 50

// eggs are the maps with an easter egg, in no particular order. A T5 map has the stat that it adds to when a party of
// two or more finishes its easter egg (t5.go: gameLine). Ascension's stat is not the level's own: the engine's script
// fixes add it (bo1-zombies/src/clientscript/cscr_parser.cpp: s_scrSourceFixes). A T6 map has no stat, and neither
// has a T7 map: the server's script in the game reports when its main quest is done (t6.go: t6Script, t7.go:
// t7Script).
var eggs = []struct{ mapName, stat string }{
	{"zombie_coast", "ZOMBIE_COAST_EGG_COOP"},
	{"zombie_temple", "ZOMBIE_TEMPLE_SIDEQUEST"},
	{"zombie_moon", "ZOMBIE_MOON_SIDEQUEST_TOTAL"},
	{"zombie_cosmodrome", "ZOMBIE_COSMO_EGG"},
	{"zm_classic_transit", ""},
	{"zm_classic_rooftop", ""},
	{"zm_classic_prison", ""},
	{"zm_classic_processing", ""},
	{"zm_classic_tomb", ""},
	{"zm_zod", ""},
	{"zm_factory", ""},
	{"zm_castle", ""},
	{"zm_island", ""},
	{"zm_stalingrad", ""},
	{"zm_genesis", ""},
	{"zm_cosmodrome", ""},
	{"zm_temple", ""},
	{"zm_moon", ""},
	{"zm_tomb", ""},
}

// hasEgg reports whether the map has an easter egg (eggs).
func hasEgg(mapName string) bool {
	return slices.ContainsFunc(eggs, func(e struct{ mapName, stat string }) bool { return e.mapName == mapName })
}

// record is a player's record on a map with a party of one size: their best round, or their fastest time through the
// map's easter egg.
type record struct {
	Map     string    `json:"map"`
	Party   int       `json:"party"` // how many players started the game
	Round   int       `json:"round,omitempty"`
	Seconds int64     `json:"seconds,omitempty"` // for an easter egg: when it was done, in seconds from round 1
	At      time.Time `json:"at"`
	Game    string    `json:"game"` // the ID of the report of the game that set it
}

// better compares a and b for ranking. It returns a negative number when a ranks first: a has the higher round, or the
// faster easter egg, or else was set first.
func better(a, b record) int {
	return cmp.Or(b.Round-a.Round, cmp.Compare(a.Seconds, b.Seconds), a.At.Compare(b.At))
}

// keep stores now in the list as the record for its map and size of party, if now is better than the record there. It
// reports whether it stored now.
func keep(list *[]record, now record) bool {
	i := slices.IndexFunc(*list, func(r record) bool { return r.Map == now.Map && r.Party == now.Party })
	switch {
	case i < 0:
		*list = append(*list, now)
	case better(now, (*list)[i]) < 0:
		(*list)[i] = now
	default:
		return false
	}
	return true
}

// keepRound sets p's best round on the map with a party of that size to round, if round is better than the record p
// had.
func (p *player) keepRound(mapName string, party, round int, game string) {
	if keep(&p.rounds, record{Map: mapName, Party: party, Round: round, At: time.Now(), Game: game}) {
		log.Printf("server: %s's best on %s with a party of %d: round %d", p.name, mapName, party, round)
	}
}

// keepEgg sets p's time through the map's easter egg with a party of that size to seconds, if that is faster than the
// time p had.
func (p *player) keepEgg(mapName string, party int, seconds int64, game string) {
	if keep(&p.eggs, record{Map: mapName, Party: party, Seconds: seconds, At: time.Now(), Game: game}) {
		log.Printf("server: %s finished the easter egg of %s with a party of %d in %d s", p.name, mapName, party, seconds)
	}
}

// records reports whether r's games set records, and have their reports kept: the games of co-op that start on round
// 1. On a map of Grief or Turned the players play against each other. A game with Starting Round (mods.go) starts its
// players on a later round, with that round's points.
func (r *room) records() bool {
	return versusOf(r.mapName) == coop && startRound(r.mods) == 1
}

// keepRounds gives res the part of every player who has been in the game (reach). In a game that sets records
// (records), it also records the round of res for each of rg's players whose character is in the game, which are the
// players that rg has a line of the scoreboard for, and keeps the report. The size of the party is the number of
// players that started the game. keepRounds then clears the lines of the scoreboard, so that the game's next lines are
// those of the players who are in it then. The caller holds l.mu.
func (l *lobby) keepRounds(r *room, rg *roomGame, res *gameResult) {
	if rg.started {
		res.lines = rg.reach(res)
	}
	if res.Round > 0 && rg.started && r.records() {
		for _, s := range rg.seats {
			if _, ok := rg.stats[s.local.String()]; ok {
				s.player.keepRound(r.mapName, len(rg.seats), res.Round, res.ID)
			}
		}
		rg.report = res
		l.keepGame(res)
	}
	rg.stats = nil
}

// reach notes what res says of the players whose character is in rg's game: their line of the scoreboard as it stands,
// and the round they have reached, which is the report's when that is later than the one they had. It returns the
// part of every player who has been in the game (lines).
func (rg *roomGame) reach(res *gameResult) []gameLine {
	for _, id := range rg.order {
		line := rg.reached[id]
		line.gone = true // but for those of res, below
		rg.reached[id] = line
	}
	for _, st := range res.Players {
		line := rg.reached[st.ID]
		if res.Round > line.round {
			line.round, line.seconds = res.Round, res.Seconds
		}
		line.playerStats, line.gone = st, false
		rg.keepLine(line)
	}
	return rg.lines(res.Players)
}

// keepLine notes a player's part in rg's game, in the place of the one that rg had of them.
func (rg *roomGame) keepLine(line gameLine) {
	if rg.reached == nil {
		rg.reached = map[string]gameLine{}
	}
	if _, was := rg.reached[line.ID]; !was {
		rg.order = append(rg.order, line.ID)
	}
	rg.reached[line.ID] = line
}

// lines returns the part of every player who has been in rg's game: first those of players, in their order, then
// those who have left, the highest score first.
func (rg *roomGame) lines(players []playerStats) []gameLine {
	lines := []gameLine{}
	for _, st := range players {
		lines = append(lines, rg.reached[st.ID])
	}
	for _, id := range rg.order {
		if line := rg.reached[id]; line.gone {
			lines = append(lines, line)
		}
	}
	slices.SortStableFunc(lines[len(players):], func(a, b gameLine) int { return b.Score - a.Score })
	return lines
}

// leaves notes the line of the scoreboard that the player of the seat left rg's game with, as the game reports it when
// their character goes ("left"). It takes the place of the line they had when the last round began, also in the report
// that the lobby keeps of the game, which has no later one when the game ends without game over.
//
// The round they reached stays what it was. A player whom no report has had yet reached none: they came after the last
// round began, or the level counts no rounds. The last player to leave is not marked as gone, and neither is one whom
// the server's end of the game takes out of it: the game ended with them in it. Nothing is noted before round 1, or
// after a game over that has a result, which is the last report.
//
// A T7 game is over as its last player leaves, and says so before their line: "over", with no line of anyone, and then
// "left". Such a game over has no result, and the game is the room's last by then (gameOver). The caller holds l.mu.
func (l *lobby) leaves(r *room, rg *roomGame, s *seat, fields []string) {
	st, ok := lineOf(fields)
	if !ok || !rg.started || r.game != rg && r.last != rg || rg.result != nil {
		return
	}
	st = rg.named(r, slices.Index(rg.seats, s), st)
	line := rg.reached[st.ID]
	line.playerStats = st
	line.gone = rg.ending == "" && slices.ContainsFunc(rg.order, func(id string) bool {
		return id != st.ID && !rg.reached[id].gone
	})
	rg.keepLine(line)
	if rg.report == nil {
		return
	}
	// a copy, as the one before may still be read (keepEvents)
	res := *rg.report
	res.Players = []playerStats{}
	for _, was := range rg.report.Players {
		if line := rg.reached[was.ID]; !line.gone {
			res.Players = append(res.Players, line.playerStats)
		}
	}
	res.lines = rg.lines(res.Players)
	rg.report = &res
	l.keepGame(&res)
}

// keepGame keeps the report of a game, as it stands or as it ended: in the database, in the place of the game's
// earlier report, and in the lobby. The lobby drops the reports that no player's record names any more, including
// this one when it set no record. The caller holds l.mu.
func (l *lobby) keepGame(res *gameResult) {
	named := map[string]bool{}
	for _, p := range l.players {
		for _, r := range slices.Concat(p.rounds, p.eggs) {
			named[r.Game] = true
		}
	}
	l.reports[res.ID] = res
	maps.DeleteFunc(l.reports, func(id string, _ *gameResult) bool { return !named[id] })
	l.unsavedGames[res.ID] = res
	l.save()
}

// on returns the records in the list that are on the map.
func on(list []record, mapName string) []record {
	var out []record
	for _, r := range list {
		if r.Map == mapName {
			out = append(out, r)
		}
	}
	return out
}

// bestOf returns the best of the records with a party of least to most players, or nil when there is none.
func bestOf(list []record, least, most int) *record {
	var best *record
	for _, r := range list {
		if r.Party >= least && r.Party <= most && (best == nil || better(r, *best) < 0) {
			best = &r
		}
	}
	return best
}

// boardRow is a player's row on a board.
type boardRow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Avatar  string `json:"avatar,omitempty"` // the player's picture (avatar)
	Round   int    `json:"round,omitempty"`
	Seconds int64  `json:"seconds,omitempty"`
	Party   int    `json:"party"`
	Game    string `json:"game"` // the ID of the game's report, in leaderboards.Games

	best record
}

// mapBoards are a map's boards, one for each category.
type mapBoards struct {
	Map      string     `json:"map"`
	Duo      []boardRow `json:"duo"`
	Squad    []boardRow `json:"squad"`
	BigSquad []boardRow `json:"bigSquad"`
}

// allRow is a player's row on a board of all the maps: the sum of their bests, and each of the bests.
type allRow struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Avatar  string   `json:"avatar,omitempty"`
	Round   int      `json:"round,omitempty"`   // the sum of their highest rounds
	Seconds int64    `json:"seconds,omitempty"` // the sum of their fastest times
	Bests   []record `json:"bests"`             // the records that are summed: their best on each map where they have one

	at time.Time // when they reached the sum: the time of the latest of their bests
}

// allBoard is a board of all the maps.
type allBoard struct {
	Rows []allRow `json:"rows"`
	Mine allRow   `json:"mine"` // the row of the player who asks, whether or not Rows has it
}

// kindBoards are the boards of one kind, the rounds or the easter eggs, of one title.
type kindBoards struct {
	Maps []mapBoards `json:"maps"` // a map's own, for each map of the kind that the server has, in the page's order
	All  allBoard    `json:"all"`  // the board of all of those maps
}

// titleBoards are the boards of one title: its id and its name, as the view has them (titleView), and its boards.
type titleBoards struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Rounds kindBoards  `json:"rounds"`
	Eggs   *kindBoards `json:"eggs,omitempty"` // the maps of it that have an easter egg, where the server has any
}

type leaderboards struct {
	Titles []titleBoards `json:"titles"` // the titles the server hosts (hosted), in that order
	// Games has the reports of the games that the boards name, by ID.
	Games map[string]*gameResult `json:"games"`
}

// board returns a board: each player's best of their records in parties of least to most players, ranked, and cut to
// the first boardRows. The caller holds l.mu.
func (l *lobby) board(players []*player, records func(*player) []record, least, most int) []boardRow {
	rows := []boardRow{}
	for _, p := range players {
		if best := bestOf(records(p), least, most); best != nil {
			rows = append(rows, boardRow{ID: p.id, Name: p.asked, Avatar: l.avatar(p), Round: best.Round,
				Seconds: best.Seconds, Party: best.Party, Game: best.Game, best: *best})
		}
	}
	slices.SortFunc(rows, func(a, b boardRow) int {
		return cmp.Or(better(a.best, b.best), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.ID, b.ID))
	})
	return rows[:min(len(rows), boardRows)]
}

// allRow returns p's row on a board of all the maps. The row has p's best of the records on each of mapNames, in that
// order, with a party of any size that a map's boards have, and the sum of those bests. The caller holds l.mu.
func (l *lobby) allRow(p *player, mapNames []string, records []record) allRow {
	row := allRow{ID: p.id, Name: p.asked, Avatar: l.avatar(p), Bests: []record{}}
	for _, name := range mapNames {
		if best := bestOf(on(records, name), 2, max(4, l.roomSize)); best != nil {
			row.Bests = append(row.Bests, *best)
			row.Round += best.Round
			row.Seconds += best.Seconds
			if best.At.After(row.at) {
				row.at = best.At
			}
		}
	}
	return row
}

// allBoard returns the board of all of mapNames. It has the row of each player with a record on one of them (allRow),
// ranked by rank and then by who reached their sum first, and cut to the first boardRows. It also has asker's own row.
// The caller holds l.mu.
func (l *lobby) allBoard(players []*player, asker *player, mapNames []string, records func(*player) []record,
	rank func(a, b allRow) int) allBoard {
	rows := []allRow{}
	for _, p := range players {
		if row := l.allRow(p, mapNames, records(p)); len(row.Bests) > 0 {
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(a, b allRow) int {
		return cmp.Or(rank(a, b), a.at.Compare(b.at), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.ID, b.ID))
	})
	return allBoard{Rows: rows[:min(len(rows), boardRows)], Mine: l.allRow(asker, mapNames, records(asker))}
}

// leaderboards returns the boards as they are now, for asker, one of the server's players. On a server where players
// sign in with Discord, the boards leave out the players who have not, as playerOf does. The caller holds l.mu.
func (l *lobby) leaderboards(asker *player) leaderboards {
	var players []*player
	for _, p := range l.players {
		if l.discord == nil || p.discord != nil {
			players = append(players, p)
		}
	}
	b := leaderboards{Titles: []titleBoards{}, Games: map[string]*gameResult{}}
	game := func(id string) {
		if res := l.reports[id]; res != nil && b.Games[id] == nil {
			b.Games[id] = l.withPlayers(res)
		}
	}
	// kind returns the boards of one kind over mapNames, ranked by rank, and adds the reports of the games they name.
	// The reports are those of the rows of the maps' boards, and of the rows of all the maps, the asker's own too, from
	// whose bests the page opens a report too. A best of such a row can be past the end of its map's board.
	kind := func(mapNames []string, records func(*player) []record, rank func(a, b allRow) int) kindBoards {
		k := kindBoards{Maps: []mapBoards{}, All: l.allBoard(players, asker, mapNames, records, rank)}
		for _, name := range mapNames {
			of := func(p *player) []record { return on(records(p), name) }
			m := mapBoards{Map: name, Duo: l.board(players, of, 2, 2), Squad: l.board(players, of, 3, 4),
				BigSquad: l.board(players, of, 5, l.roomSize)}
			k.Maps = append(k.Maps, m)
			for _, row := range slices.Concat(m.Duo, m.Squad, m.BigSquad) {
				game(row.Game)
			}
		}
		for _, row := range append(slices.Clone(k.All.Rows), k.All.Mine) {
			for _, r := range row.Bests {
				game(r.Game)
			}
		}
		return k
	}
	for _, t := range l.hosted() {
		var mapNames, eggMaps []string
		for _, name := range l.maps() {
			if titleOf(name) != t.id() || versusOf(name) != coop {
				continue
			}
			mapNames = append(mapNames, name)
			if hasEgg(name) {
				eggMaps = append(eggMaps, name)
			}
		}
		// Rounds rank by the higher sum. Easter eggs rank by the higher number of easter eggs, then by the lower sum
		// of their times.
		tb := titleBoards{ID: t.id(), Name: t.label(),
			Rounds: kind(mapNames, func(p *player) []record { return p.rounds },
				func(x, y allRow) int { return y.Round - x.Round })}
		if len(eggMaps) > 0 {
			k := kind(eggMaps, func(p *player) []record { return p.eggs },
				func(x, y allRow) int { return cmp.Or(len(y.Bests)-len(x.Bests), cmp.Compare(x.Seconds, y.Seconds)) })
			tb.Eggs = &k
		}
		b.Titles = append(b.Titles, tb)
	}
	return b
}

// serveLeaderboards answers GET /lobby/leaderboards for one of the server's players.
func (l *lobby) serveLeaderboards(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	l.mu.Lock()
	defer l.mu.Unlock()
	asker := l.playerOf(bearer(req))
	if asker == nil {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(struct {
			Error string `json:"error"`
		}{l.unknown().Error()})
		return
	}
	json.NewEncoder(w).Encode(l.leaderboards(asker))
}
