// Two players play a room's games of Black Ops on Plutonium, each from a PC of their own, as Black Ops II's players do
// (bo2coop.spec.ts, t6.ts). The host picks Plutonium for the room, which a page without the map can then be ready in.
// Round 1 waits for both of them. In the first game one of them pays for a door, and pays as much elsewhere, and only
// the door counts. They go down together, which is game over, and the round is on the leaderboards of Black Ops. In the
// room's next game they finish Ascension's easter egg, which that map's level credits nowhere itself. Then Ann's game
// crashes, and she is back in the room's game with a new one, while the room's game has yet to miss the first. Bob
// leaves the room and is out of the game.
import { expect, test } from '../fixtures';
import { gameOver, makeRoom, playGame, t6Boards } from '../t6';

test.use({ serverOptions: { t6: true } });

test("two players play a room's games of Black Ops on Plutonium", async ({ server, t6 }) => {
  const players = await Promise.all([t6.player('Ann'), t6.player('Bob')]);
  const [ann, bob] = players;
  const room = await makeRoom(server, players, 'zombie_theater', { plutonium: true });
  const { from } = await playGame(server, room, players, (rows) => rows.every((p) => !p.down));
  const joined = server.all(new RegExp(`^relay: room ${room}: (Ann|Bob) joined over UDP, as `), from);
  expect(joined.map((l) => /^relay: room \w+: (\w+) joined/.exec(l)![1]), 'the players joined in the order of their places')
    .toEqual(['Ann', 'Bob']);
  const said = (line: string) => server.lines.findIndex((l, i) => i >= from && l === line);
  const begun = said(`[${room}] zombies_lobby: round 1`);
  expect(begun, 'round 1 began').toBeGreaterThan(-1);
  for (const name of ['Ann', 'Bob']) {
    expect(server.lines.slice(from, begun).some((l) => l.startsWith(`relay: room ${room}: ${name} joined over UDP`)),
      `${name} had joined by then`).toBe(true);
  }
  await ann.shot('joined');

  const over = server.mark();
  await server.console(`${room} set steer_pay bob`);
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_steer: Bob paid \\d+$`), 10_000, over);
  await server.console(`${room} set steer_door bob`);
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_steer: Bob paid \\d+ at a door$`), 10_000, over);
  await server.console(`${room} set steer_down all`);
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_steer: downed 2 of all$`), 10_000, over);
  await gameOver(server, room, '1', over);
  const result = (await ann.view()).room?.result;
  expect(result?.map, "the result's map").toBe('zombie_theater');
  expect(result?.round, "the result's round").toBe(1);
  expect(result?.players.map((p) => [p.name, p.doors, p.downs]).sort(), "the result's players, with doors and downs")
    .toEqual([['Ann', 0, 1], ['Bob', 1, 1]]);
  const kino = (await t6Boards(server, ann, 't5')).find((m) => m.map === 'zombie_theater');
  expect(kino?.duo.map((r) => r.name).sort(), "Kino's board of two players").toEqual(['Ann', 'Bob']);
  // the end plays out, and the server stops the game
  await server.waitFor(new RegExp(`^server: room ${room}'s game ended: quit$`), 60_000, over);

  expect((await ann.say('room', { map: 'zombie_cosmodrome' })).trim(), 'the room goes to Ascension').toBe('{}');
  const next = await playGame(server, room, players, (rows) => rows.every((p) => !p.down));
  await server.console(`${room} set steer_egg 1`);
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_lobby: egg 0 0 1$`), 30_000, next.from);
  const ascension = await server.poll('the easter egg is on the leaderboards', 10_000, async () =>
    (await t6Boards(server, ann, 't5', 'eggs')).find((m) => m.map === 'zombie_cosmodrome' && m.duo.length === 2));
  expect(ascension.duo.map((r) => r.name).sort(), "Ascension's board of two players").toEqual(['Ann', 'Bob']);
  // the room's game waits 600 s for a player it hears nothing from (playGame), so it has Ann's first game still
  const crashed = server.mark();
  await ann.crash();
  await server.waitFor(new RegExp(`^server: room ${room}: Ann's game is back; the game first drops the one it still has$`),
    300_000, crashed);
  const again = await server.waitFor(new RegExp(`^server: Ann is in room ${room}'s game`), 300_000, crashed);
  expect(again, 'Ann is back').toBeTruthy();
  await ann.shot('back');
  const left = server.mark();
  expect((await bob.say('leave')).trim(), 'Bob leaves the room').toBe('{}');
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_lobby: left 1 \\d+ \\d+ 0 0 0 0 0 0$`), 10_000, left);
  await ann.shot('alone');
});
