// A room of Black Ops on Plutonium: its host picks that over the browser in the room's settings, and the room has what
// a room of a game on the players' own PCs has, and none of what is the browser's: no map to get, no mods, and no
// options menu of the game in the browser. Its players join by hand, as a Black Ops II room's do (bo2.spec.ts), and
// its game counts on the leaderboards of Black Ops, with nothing that says where it was played. Back in the browser,
// the room is as it was. The lobby's Play local has the same choice, for a player alone: on Plutonium, its button
// opens the launcher, as it does for Black Ops II, and the view has that game's way to Plutonium's online servers.
import { createSocket, type Socket } from 'node:dgram';
import { expect, joinRoom, makeRoom, test } from '../fixtures';

test.use({ serverArgs: ['-max-players', '6'] });

/** Joins a room's game as a player's Plutonium does (bo2.spec.ts: plutonium). */
async function plutonium(port: number, name: string): Promise<Socket> {
  const socket = createSocket('udp4');
  const answered = new Promise<void>((resolve) => socket.once('message', () => resolve()));
  const ask = () => socket.send(Buffer.from('\xff\xff\xff\xffconnect ' + name, 'latin1'), port, '127.0.0.1');
  ask();
  const timer = setInterval(ask, 500);
  await answered;
  clearInterval(timer);
  return socket;
}

test('a room of Black Ops plays on Plutonium, where its host picks that', async ({ server, player }) => {
  const ann = await player('Ann');
  const bob = await player('Bob');
  const code = await makeRoom(ann);
  await joinRoom(bob, code);

  // in the browser, as a room starts
  const on = ann.locator('#playsonsetting').getByRole('radio');
  await expect(on).toHaveText(['Browser', 'Plutonium']);
  await expect(ann.locator('#playsonsetting')).toContainText('Platform'); // the setting's name, as Play local has it
  await expect(ann.getByRole('radiogroup', { name: 'Platform' })).toBeVisible();
  await expect(ann.locator('#playsonsetting button[aria-checked=true]')).toHaveText('Browser');
  await expect(bob.locator('#playsontext')).toHaveText('Browser');
  await expect(bob.locator('#playsondesc')).toHaveText('The game runs in the browser.');
  await expect(bob.locator('#playsonsetting .seg')).toBeHidden();
  await expect(ann.locator('#sizesetting button')).toHaveCount(5); // 2 to 6
  await ann.locator('#tabmods').click();
  await ann.getByRole('switch', { name: 'Grief' }).click();
  await expect(bob.locator('#modsnames')).toHaveText('Grief');
  await ann.locator('#tabsettings').click();
  await expect(ann.locator('#roomsettings')).toBeVisible();
  await expect(ann.locator('#pcbox')).toBeHidden();

  // each option has room for its name
  for (const b of await on.all()) {
    expect(await b.evaluate((x) => x.scrollWidth <= x.clientWidth), `${await b.textContent()} fits its button`).toBe(true);
  }

  // on Plutonium; Bob has the Mods tab open, which the room then has no more
  await bob.locator('#tabmods').click();
  await on.filter({ hasText: 'Plutonium' }).click();
  await expect(bob.locator('#playsontext')).toHaveText('Plutonium');
  await expect(bob.locator('#playsondesc')).toHaveText('The game runs on Plutonium.');
  for (const page of [ann, bob]) {
    await expect(page.locator('#roomsettings')).toBeHidden(); // the options menu of the game in the browser
    await expect(page.locator('#modsline')).toBeHidden();
    await expect(page.locator('#tabmods')).toBeHidden();
    await expect(page.locator('#panelmods')).toBeHidden();
    await expect(page.locator('#panelsettings')).toBeVisible();
    await expect(page.locator('#pcbox')).toBeVisible();
    await expect(page.locator('#launchgame')).toBeVisible();
    await expect(page.locator('#ready')).toHaveText('Connect'); // whatever the page has of the map
    await expect(page.locator('#members')).not.toContainText('Missing map');
  }
  await expect(ann.locator('#sizesetting button')).toHaveCount(3); // 2 to 4
  await expect(ann.locator('#maptitle')).toHaveText('Kino der Toten');
  await ann.locator('#mapgrid').getByRole('radio', { name: 'Moon', exact: true }).click();
  await expect(bob.locator('#maptitle')).toHaveText('Moon');
  // the list of rooms says it to a player who has yet to join
  const cy = await player('Cy');
  await expect(cy.locator('#rooms li').first()).toContainText('Black Ops · Plutonium · Ann\'s room');

  for (const page of [ann, bob]) {
    await page.locator('#pchandrow').getByText('Join by hand').click();
    await expect(page.locator('#pchandhow')).toContainText('In the console of Black Ops Zombies');
    await expect(page.locator('#pcconsole')).toHaveText(/^password [0-9a-f]+;connect [^;]+:\d+$/);
    await page.locator('#ready').click();
  }
  await expect(ann.locator('#ready')).toHaveText('Join by hand');
  for (const b of await on.all()) await expect(b).toBeDisabled(); // not while the room's game runs
  const games = await Promise.all([plutonium(server.port, 'Ann'), plutonium(server.port, 'Bob')]);
  for (const page of [ann, bob]) await expect(page.locator('#ready')).toHaveText('In game');
  server.command(`${code} round 3`);
  server.command(`${code} egg`);
  await server.waitFor(/^server: Bob finished the easter egg of zombie_moon with a party of 2 in \d+ s$/);
  server.command(`${code} over 5`);
  for (const page of [ann, bob]) {
    await expect(page.locator('#resulttitle')).toHaveText('Round 5');
    await expect(page.locator('#results')).not.toContainText('Plutonium');
  }
  for (const game of games) game.close();

  // the leaderboards of Black Ops have the game, as they have one in the browser
  await ann.locator('#resultsback').click();
  await ann.locator('#boardsopen').click();
  await expect(ann.locator('#boardtitles button[aria-checked=true]')).toHaveText('Black Ops');
  await expect(ann.locator('#boardtables .tile.lit .name')).toHaveText('Moon');
  await ann.locator('#boardtabs').getByRole('radio', { name: 'Easter eggs' }).click();
  await expect(ann.locator('#boardtables .tile.lit.gold .name')).toHaveText('Moon');
  await expect(ann.locator('#boards')).not.toContainText('Plutonium');
  await ann.locator('#boardsopen').click();

  // back in the browser
  await on.filter({ hasText: 'Browser' }).click();
  await expect(bob.locator('#playsontext')).toHaveText('Browser');
  await expect(ann.locator('#roomsettings')).toBeVisible();
  await expect(ann.locator('#pcbox')).toBeHidden();
  await expect(ann.locator('#tabmods')).toBeVisible();
  await expect(ann.locator('#sizesetting button')).toHaveCount(5);
  // a room of another game has nothing to pick
  await ann.locator('#titlepick').getByRole('radio', { name: 'Black Ops II', exact: true }).click();
  await expect(ann.locator('#maptitle')).toHaveText('TranZit');
  await expect(ann.locator('#playsonsetting')).toBeHidden();
});

test('Play local starts Black Ops on Plutonium, where the player picks that over the browser', async ({ server, player }) => {
  const ann = await player('Ann');
  await ann.locator('#soloopen').click();
  // in the browser, as the view starts: a map to pick, and in the panel, over its button, what Black Ops plays on
  expect(await ann.locator('#solo aside > *').evaluateAll((all) => all.slice(0, 3).map((e) => e.id)))
    .toEqual(['solohead', 'soloonrow', 'playalone']);
  await expect(ann.locator('#soloonrow .label')).toHaveText('Platform');
  const on = ann.getByRole('radiogroup', { name: 'Platform' }).getByRole('radio');
  await expect(on).toHaveText(['Browser', 'Plutonium']);
  await expect(ann.locator('#soloon button[aria-checked=true]')).toHaveText('Browser');
  await expect(ann.locator('#solokicker')).toHaveText('Map');
  await expect(ann.locator('#solomaps').getByRole('radio', { name: 'Kino der Toten', exact: true }))
    .toHaveAttribute('aria-checked', 'true');
  await expect(ann.locator('#playalone')).toHaveText('Play');
  await expect(ann.locator('#solo #settings')).toBeVisible();
  await expect(ann.locator('#pcinstall')).toBeHidden();
  // each option has room for its name
  for (const b of await on.all()) {
    expect(await b.evaluate((x) => x.scrollWidth <= x.clientWidth), `${await b.textContent()} fits its button`).toBe(true);
  }

  // on Plutonium: the game on this PC, as Black Ops II is there, with no map to pick, and nothing of the browser's
  await on.filter({ hasText: 'Plutonium' }).click();
  await expect(ann.locator('#soloon button[aria-checked=true]')).toHaveText('Plutonium');
  await expect(ann.locator('#solotitles button[aria-checked=true]')).toHaveText('Black Ops');
  await expect(ann.locator('#solokicker')).toHaveText('Game');
  await expect(ann.locator('#solotitle')).toHaveText('Black Ops');
  await expect(ann.locator('#solodesc')).toHaveText(
    'Launches the game on this PC through Plutonium, in LAN mode. Offline, and no account needed.');
  await expect(ann.locator('#soloimg')).toBeHidden();
  await expect(ann.locator('#solomaps')).toBeHidden();
  await expect(ann.locator('#settings')).toBeHidden(); // the options menu of the game in the browser
  await expect(ann.locator('#pcget')).toHaveText('First time? Install Zombies Launcher.');
  await expect(ann.locator('#playalone')).toHaveText('Connect');
  // the way to Plutonium's online servers, folded under the game's words as under Black Ops II's, with this game's
  // name in the step that is at it
  const own = ann.locator('#soloown');
  await expect(own.getByRole('list')).toBeHidden();
  await own.getByRole('button', { name: "For Plutonium's online servers" }).click();
  await expect(own.getByRole('listitem')).toHaveText([
    "Download and run Plutonium's own launcher.",
    'Sign in with a free Plutonium account.',
    'At Black Ops, press Setup, choose your game folder, then press Play.',
  ]);

  // Her launcher, at Black Ops, with the game on this PC: the button launches it. A press goes to the launcher that
  // runs, through the server, and asks for a game of Black Ops alone.
  await expect(ann.locator('#playbat')).toHaveText(/ [0-9a-f]{16}$/);
  const key = ((await ann.locator('#playbat').textContent()) || '').split(' ').pop();
  const headers = { Authorization: 'Key ' + key, 'Zombies-Launcher-Version': '10' };
  const at = (more = '') => fetch(server.url + '/launcher/play?of=t5&ready=1&has=' +
    encodeURIComponent('zone/Common/zombie_theater.ff') + more, { headers });
  expect((await at()).status).toBe(200);
  await expect(ann.locator('#playalone')).toHaveText('Launch game');
  await expect(ann.locator('#playalone')).not.toHaveAttribute('aria-disabled', 'true');
  await expect(ann.locator('#pcinstall')).toBeHidden();
  const pressed = ann.waitForResponse('**/lobby/press');
  await ann.locator('#playalone').click();
  expect(await (await pressed).json()).toEqual({});
  const play = await (await at()).json();
  expect(play.press).toEqual({ id: expect.any(String), solo: true, of: 't5' });
  expect(play.room).toBeUndefined();
  expect((await at('&game=1&took=' + play.press.id)).status).toBe(200);
  await expect(ann.locator('#playalone')).toHaveText('Game running');
  expect((await at()).status).toBe(200); // the game is closed
  await expect(ann.locator('#playalone')).toHaveText('Launch game');

  // the browser keeps the pick, and what the launcher said of the game on this PC
  expect((await fetch(server.url + '/launcher/stopped', { method: 'POST', headers })).status).toBe(200);
  await ann.reload();
  await expect(ann.locator('#soloon button[aria-checked=true]')).toHaveText('Plutonium');
  await expect(ann.locator('#solotitle')).toHaveText('Black Ops');
  await expect(ann.locator('#playalone')).toHaveText('Launch game');
  // another game has nothing to pick, and its own name in the steps, which she opens again in the page that loaded;
  // Black Ops is on Plutonium still when she comes back to it, with its own name in them
  const titles = ann.locator('#solotitles');
  await titles.getByRole('radio', { name: 'Black Ops II', exact: true }).click();
  await expect(ann.locator('#solotitle')).toHaveText('Black Ops II');
  await expect(ann.locator('#soloonrow')).toBeHidden();
  await own.getByRole('button', { name: "For Plutonium's online servers" }).click();
  await expect(own.getByRole('listitem').last())
    .toHaveText('At Black Ops II, press Setup, choose your game folder, then press Play.');
  await titles.getByRole('radio', { name: 'Black Ops', exact: true }).click();
  await expect(ann.locator('#soloon button[aria-checked=true]')).toHaveText('Plutonium');
  await expect(ann.locator('#playalone')).toHaveText('Launch game');
  await expect(own.getByRole('listitem')).toHaveCount(3);
  await expect(own.getByRole('listitem').last())
    .toHaveText('At Black Ops, press Setup, choose your game folder, then press Play.');

  // a page that can't reach its server still offers it, as it does Black Ops II: the launcher then plays from what
  // the PC has
  await ann.route('**/lobby/**', (route) => route.abort());
  await ann.reload();
  await expect(ann.locator('#rooms')).toContainText('No connection to the server.', { timeout: 20000 });
  await expect(ann.locator('#soloon button[aria-checked=true]')).toHaveText('Plutonium');
  await expect(ann.locator('#solotitle')).toHaveText('Black Ops');
  await expect(ann.locator('#playalone')).toHaveText('Launch game');
  // back in the browser, the view is the map's again
  await on.filter({ hasText: 'Browser' }).click();
  await expect(own).toBeHidden();
  await expect(ann.locator('#solokicker')).toHaveText('Map');
  await expect(ann.locator('#solotitle')).toHaveText('Kino der Toten');
  await expect(ann.locator('#solomaps')).toBeVisible();
  await expect(ann.locator('#playalone')).not.toHaveText('Launch game');
});

test("Play local has Black Ops on Plutonium alone on a page that can't run the game", async ({ player }) => {
  const ann = await player('Ann');
  // a page that is not secure, as one over plain HTTP on a network is: the browser runs no game on it
  await ann.context().addInitScript(() => { globalThis.standinLacks = 'secure'; });
  await ann.reload();
  // Go opens the view all the same, for the games of this PC: Black Ops among them, with nothing to pick
  await expect(ann.locator('#soloopen')).toBeEnabled();
  await ann.locator('#soloopen').click();
  await expect(ann.locator('#solotitle')).toHaveText('Black Ops');
  await expect(ann.locator('#solokicker')).toHaveText('Game');
  await expect(ann.locator('#soloonrow')).toBeHidden();
  await expect(ann.locator('#solomaps')).toBeHidden();
  await expect(ann.locator('#playalone')).toHaveText('Connect');
  await ann.locator('#solotitles').getByRole('radio', { name: 'Black Ops II', exact: true }).click();
  await expect(ann.locator('#solotitle')).toHaveText('Black Ops II');
  await expect(ann.locator('#playalone')).toHaveText('Connect');
});

test.describe('a server that sends game files', () => {
  test.use({ serverArgs: ['-download-rate', 'unlimited'] });

  test('offers Black Ops to a player whose PC has none, in a room on Plutonium', async ({ server, player }) => {
    const ann = await player('Ann');
    await makeRoom(ann);
    await ann.locator('#playsonsetting').getByRole('radio', { name: 'Plutonium' }).click();
    await expect(ann.locator('#ready')).toHaveText('Connect');
    // what her launcher says of her PC: which maps its copy of the game has, or with null that it has no copy
    await expect(ann.locator('#playbat')).toHaveText(/ [0-9a-f]{16}$/);
    const key = ((await ann.locator('#playbat').textContent()) || '').split(' ').pop();
    const says = async (has: string | null) => (await fetch(server.url + '/launcher/play?of=t5&ready=1&' +
      (has === null ? 'none=1' : 'has=' + encodeURIComponent(has)), {
      headers: { Authorization: 'Key ' + key, 'Zombies-Launcher-Version': '10' },
    })).status;
    expect(await says(null)).toBe(200);
    await expect(ann.locator('#members li.mine .badge')).toHaveText('Missing map');
    await expect(ann.locator('#ready')).toHaveText('Download');
    await expect(ann.locator('#ready')).toHaveAttribute('data-does', 'download');
    await expect(ann.locator('#roomnote')).toBeHidden();
    // A copy of the game from elsewhere, on a PC that lacks what the launcher can't get: the room says what to do, with
    // the page that has it as a link, which stays the same link while the lobby's views come.
    const failed = async (text: string) => (await fetch(server.url + '/launcher/files', { method: 'POST',
      headers: { Authorization: 'Key ' + key, 'Zombies-Launcher-Version': '10' }, body: JSON.stringify({ failed: text }),
    })).status;
    const setup = 'https://www.microsoft.com/download/details.aspx?id=35';
    const text = `Black Ops needs files of DirectX that this PC lacks (d3dx9_43.dll). Install DirectX from ${setup}, then press Try again.`;
    expect(await failed(text)).toBe(200);
    await expect(ann.locator('#roomnote')).toHaveText(text);
    await expect(ann.locator('#ready')).toHaveText('Try again');
    const link = ann.locator('#roomnote a');
    await expect(link).toHaveText(setup);
    await expect(link).toHaveAttribute('href', setup);
    await link.evaluate((a) => { a.dataset.same = '1'; });
    const bob = await player('Bob');
    await joinRoom(bob, (await ann.locator('#roomcode').textContent()) || '');
    await expect(ann.locator('#members')).toContainText('Bob');
    await expect(link).toHaveAttribute('data-same', '1');
    await bob.locator('#leave').click();
    expect(await failed('')).toBe(200);
    await expect(ann.locator('#roomnote')).toBeHidden();
    expect(await says('zone/Common/zombie_theater.ff')).toBe(200);
    await expect(ann.locator('#members li.mine .badge')).toHaveText('Not ready');
    await expect(ann.locator('#ready')).toHaveText('Need 1 more');
  });
});
