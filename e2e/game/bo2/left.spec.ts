// A player who leaves a room's game of Black Ops II is in its report, with what they left with. Two players (t6.ts) play
// Town with the zombies away (steer.gsc). Bob earns 250 points in round 1 and leaves the room, which has the server kick
// his game. The game's script says his line of the scoreboard after that (server/t6.go: t6Script, "left"), in the game's
// output: what the game prints during the kick is in the remote console's answer, which the server does not read. Ann
// plays on alone and goes down, which is game over, and the report has both: Ann, then Bob, who left on round 1 with the
// points that he had not when the round began.
import { expect, test } from '../fixtures';
import { gameOver, makeRoom, playGame, steerReport, t6Boards } from '../t6';

test.use({ serverOptions: { t6: true } });
test.skip(!process.env.ZOMBIES_TEST_T6, 'no Black Ops II game files (ZOMBIES_T6 in .env)');

test("a player who left a room's game of Black Ops II is in its report", async ({ server, t6 }) => {
  const players = await Promise.all([t6.player('Ann'), t6.player('Bob')]);
  const [ann, bob] = players;
  const room = await makeRoom(server, players, 'zm_standard_town');
  const { from, rows } = await playGame(server, room, players, (all) => all.every((p) => !p.down));
  const had = rows.find((p) => p.name === 'Bob')!.score;
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_lobby: round 1$`), 60_000, from);

  const left = server.mark();
  await server.console(`${room} set steer_earn Bob`);
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_steer: Bob earned 250$`), 10_000, left);
  expect((await bob.say('leave')).trim(), 'Bob leaves the room').toBe('{}');
  const said = await server.waitFor(new RegExp(`^\\[${room}\\] zombies_lobby: left [0-9]+( [0-9]+){8}$`), 20_000, left);
  expect(said.split(' ').slice(4, 6).map(Number), "Bob's points, earned and left to spend").toEqual([had + 250, had + 250]);

  await server.poll('Ann plays on alone', 30_000, async () => {
    const { started, rows: there } = await steerReport(server, room);
    return started && there.map((p) => p.name).join() === 'Ann';
  });

  const over = server.mark();
  await server.console(`${room} set steer_down all`);
  await server.waitFor(new RegExp(`^\\[${room}\\] zombies_steer: downed 1 of all$`), 10_000, over);
  await gameOver(server, room, '1', over);
  expect(server.all(new RegExp(`^\\[${room}\\] zombies_lobby: left `), from), 'one player left').toHaveLength(1);
  const result = (await ann.view()).room?.result;
  const lines = result?.players.map((p) => `${p.name} ${p.left ? `left on round ${p.leftRound}` : 'stayed'}`);
  expect(lines, "the report's players").toEqual(['Ann stayed', 'Bob left on round 1']);
  expect(result?.players[1].score, "Bob's points in the report").toBe(had + 250);
  const town = (await t6Boards(server, ann)).find((m) => m.map === 'zm_standard_town');
  expect(town?.duo.map((r) => `${r.name} ${r.round}`).sort(), "Town's board of two players").toEqual(['Ann 1', 'Bob 1']);
});
