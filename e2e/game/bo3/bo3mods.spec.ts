// A room's game of Black Ops III with Starting Round: Steam's dedicated server of the game, on BOIII, starts its level
// on the room's round. The tests have no Black Ops III player, so no game joins it: Ann has no page, and says that
// she joins by hand, which a room takes without a launcher. The game starts all the same, and the server's script in
// it reports the round that the level is on as its scripts start, before anyone is in (server/t7.go: t7Script). That
// is the round that the level read from the game's own setting, which the script set from the room's.
//
// The game's config can't set it: the game execs its own settings of Zombies again after the config, as it makes its
// lobby and as it sets the game up, and a game whose config alone had the round started on round 1.
//
// The script puts the setting back to 1 once the level has read it, before it says that the level runs: a player's
// round counter counts from their game's copy of the setting, and showed round 30 as 1. The level is on round 30 all
// the same, as the script reports after it. What a player's game shows has no test here.
import { expect, test } from '../fixtures';

test.use({ serverOptions: { t7: true } });
test.skip(!process.env.ZOMBIES_TEST_T7, 'no Black Ops III game files (ZOMBIES_T7 and ZOMBIES_T7_SERVER in .env)');

// Shadows of Evil, the map that every copy of the game has
const MAP = 'zm_zod';

test("a room's game of Black Ops III starts its level on the room's Starting Round", async ({ server, api }) => {
  const ann = await api.player('Ann');
  const say = async (action: string, body: object) => {
    const answer = await ann.say(action, body);
    if (answer.trim() !== '{}') throw new Error(`Ann could not say ${action} ${JSON.stringify(body)}: ${answer}`);
  };
  await say('create', { map: MAP, private: true });
  await say('room', { mods: ['startround=30'] });
  await say('hand', { hand: true });
  await say('ready', { ready: true });
  const room = await server.poll("Ann's room is in the log", 10_000, async () => server.roomOf('Ann'));

  // the level's scripts start, on the room's round: the server's first game brings its copy of BOIII up to date
  const level = await server.waitFor(new RegExp(`^\\[${room}\\] zombies_lobby: level$`), 900_000);
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_lobby: mod startround 30$`), 30_000,
    server.lines.indexOf(level));
  expect(server.find(new RegExp(`^\\[${room}\\] .*(script error|Script error|compile error|Unknown function)`, 'i')),
    "an error of the server's script in the game").toBeUndefined();
  await server.console(`${room} quit`);
});
