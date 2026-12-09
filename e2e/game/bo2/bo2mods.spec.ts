// A Black Ops II room's mods, which the server's script in the room's game implements (server/t6.go: t6Script). Two
// players play a room's game on Town with Zombie Cap at 32 and Unique Wall Weapons on. The level then lets 32 zombies
// be alive at once. Ann gets a gun off the wall, and both stand at its wall buy (steer.gsc): the script hides the wall
// buy's prompt from Bob, and not from Ann. The game's result names the mods.
//
// Starting Round is the game's own setting, which the server gives the room's game (t6Prepare): a game with it at 30
// starts on round 30, each player with 500 points for each round, and its rounds are no records.
//
// On Origins, a generator's capture keeps some of the zombies at once for itself. With Zombie Cap at 32, the map
// counts them down from 32 the moment it sets its limit: the script has taken the place of the map's function.
import { expect, test } from '../fixtures';
import { gameOver, makeRoom, playGame, t6Boards } from '../t6';

test.use({ serverOptions: { t6: true } });
test.skip(!process.env.ZOMBIES_TEST_T6, 'no Black Ops II game files (ZOMBIES_T6 in .env)');

test("a room's game of Black Ops II has the room's mods", async ({ server, t6 }) => {
  const mods = ['uniquewallweapons', 'zombiecap=32'];
  const players = await Promise.all([t6.player('Ann'), t6.player('Bob')]);
  const [ann] = players;
  const room = await makeRoom(server, players, 'zm_standard_town', { mods });
  expect(await ann.say('room', { mods: ['grief'] }), 'no Grief on in a room of Black Ops II, where it is a mode')
    .toContain("Black Ops II games can't have Grief.");
  const { from } = await playGame(server, room, players, (rows) => rows.every((p) => !p.down));
  for (const mod of ['uniquewallweapons 1', 'zombiecap 32']) {
    expect(server.all(new RegExp(`^\\[${room}\\] zombies_lobby: mod ${mod}$`), from), `the game has ${mod}`)
      .toHaveLength(1);
  }

  await server.console(`${room} set steer_limit 1`);
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_steer: the zombies at once are 32$`), 10_000, from);

  await server.console(`${room} set steer_wall Ann`);
  const has = await server.waitFor(new RegExp(`^\\[${room}\\] zombies_steer: Ann has \\S+ off the wall$`), 10_000,
    from);
  const weapon = / has (\S+) off the wall$/.exec(has)![1];
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_lobby: wall ${weapon} Bob$`), 30_000, from);
  await ann.shot('wall');
  expect(server.all(new RegExp(`^\\[${room}\\] zombies_lobby: wall ${weapon} Ann$`), from),
    'the wall buy is not hidden from Ann, who has its gun').toEqual([]);

  const over = server.mark();
  await server.console(`${room} set steer_down all`);
  await gameOver(server, room, '1', over);
  expect((await ann.view()).room?.result?.mods, "the result's mods").toEqual(mods);
});

test("a room's game of Black Ops II starts on the room's Starting Round, and sets no records", async ({ server, t6 }) => {
  const mods = ['startround=30'];
  const players = await Promise.all([t6.player('Ann'), t6.player('Bob')]);
  const [ann] = players;
  const room = await makeRoom(server, players, 'zm_standard_town', { mods });
  const { from, rows } = await playGame(server, room, players, (rows) => rows.every((p) => !p.down));
  // the game's own setting has the round, and the level starts on it, with 500 points for each round
  expect(server.all(new RegExp(`^\\[${room}\\] zombies_lobby: mod startround 30$`), from),
    'the game has startround 30').toHaveLength(1);
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_lobby: round 30$`), 60_000, from);
  expect(server.all(new RegExp(`^\\[${room}\\] zombies_lobby: round ([1-9]|[12][0-9])$`), from),
    'no round before round 30').toEqual([]);
  for (const p of rows) expect(p.score, `${p.name}'s points at the start`).toBeGreaterThanOrEqual(15000);

  const over = server.mark();
  await server.console(`${room} set steer_down all`);
  await gameOver(server, room, '30', over);
  const result = (await ann.view()).room?.result;
  expect([result?.round, result?.mods], "the result's round and mods").toEqual([30, mods]);
  expect((await t6Boards(server, ann)).flatMap((m) => [...m.duo, ...m.squad, ...m.bigSquad]), 'no records')
    .toEqual([]);
});

test("on Origins, a generator's capture counts down from Zombie Cap's 32", async ({ server, t6 }) => {
  const players = await Promise.all([t6.player('Ann'), t6.player('Bob')]);
  const room = await makeRoom(server, players, 'zm_classic_tomb', { mods: ['zombiecap=32'] });
  const { from } = await playGame(server, room, players, (rows) => rows.every((p) => !p.down));
  await server.console(`${room} set steer_limit 1`);
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_steer: the zombies at once are 32$`), 10_000, from);
  // no generator is being captured, so the capture's zombies are none
  await server.console(`${room} set steer_capture 1`);
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_steer: a capture leaves the round 32 zombies at once$`),
    10_000, from);
  // and the limit stays there: the script does not take the map's value for one to add to
  await new Promise((done) => setTimeout(done, 1000));
  const after = server.mark();
  await server.console(`${room} set steer_limit 1`);
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_steer: the zombies at once are 32$`), 10_000, after);

  const over = server.mark();
  await server.console(`${room} set steer_down all`);
  await gameOver(server, room, '1', over);
});
