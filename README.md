# go-test-bds

Headless Bedrock clients for testing Minecraft Script API add-ons against
a real Bedrock Dedicated Server (BDS). Run several players together, inspect
the packets each one received, and compare those observations with server state.

The Go executable uses [gophertunnel](https://github.com/Sandertv/gophertunnel)
to connect the bots. The TypeScript SDK runs inside your add-on. It includes
player actions, packet observations, assertions, cleanup hooks and structured
CI reporting. Neither piece requires a browser, GPU, game installation or
vanilla texture download.

For screenshots, focus and control layout, drive a separate game client.
A bot can verify a form's contents or a selected index. Only the player who
opened a private form can capture the pixels it produced.

## How a test runs

The addon is the test runner. The bot is a player. Chat is the wire between
them, because chat is the only bidirectional channel the Script API has to a
client.

1. **Boot an isolated server for offline tests.** Use a disposable BDS world
   that accepts the offline bot identities. Dial the test server directly.
   Leave live server authentication and allowlists unchanged.
2. **Start the bots.** One process, as many clients as you ask for. They show
   up as normal players, with a stable UUID across runs so persisted player
   data still matches.
3. **Start the suite from the addon.** A script event is the usual trigger, so
   CI can fire a run from the BDS console instead of editing the pack.
4. **The addon sends an instruction as chat**, prefixed `[RUN_ACTION]`. The bot
   performs it and answers with `[STATUS]`. The addon catches that in
   `beforeEvents.chatSend` and cancels it, so the traffic never reaches other
   players. Big replies (a form with dozens of buttons) split into
   `[STATUSPART]` chunks.
5. **Every instruction carries an id.** The response echoes it. Two bots can
   act at once without resolving each other's promises, and each instruction
   can time out on its own.
6. **Assert both sides.** The Script API is what the server believes.
   Observation instructions (`getState`, `getInventory`, `getForm`, `getBlock`,
   `getNearbyEntities`, `getMessages`, `getTitle`) return what the _client_ was told. A
   desync the server cannot see is a failed test. That is the point.
7. **Clean up even when the test fails.** `ctx.track` runs in reverse on pass,
   fail, or timeout. Register the cleanup when you create the thing, or the
   first failure leaves entities behind and the next test fails for the wrong
   reason.
8. **Print a result CI can read.** One `[GOTESTBDS]` JSON line per event on
   stdout. Capture and report any native game evidence separately.

```mermaid
sequenceDiagram
  participant CI
  participant BDS
  participant Addon
  participant Bot
  CI->>BDS: start, online-mode off
  CI->>Bot: go run
  Bot->>BDS: join as a real client
  CI->>BDS: scriptevent ns:run
  Addon->>Bot: [RUN_ACTION] over chat
  Bot->>BDS: the packets a player would send
  Bot-->>Addon: [STATUS], cancelled
  Addon->>Addon: assert server world and client view
  Addon-->>CI: [GOTESTBDS] JSON on stdout
```

An external program can drive the same bots without the addon in the loop.
`--control` (default `127.0.0.1:24781`) serves `GET /bots` and
`POST /bots/{name}/instruction`. Set `GOTESTBDS_CONTROL_TOKEN` if that port is
reachable past loopback. The header is the raw token, no `Bearer` prefix.

Use `--skin trainer.png` for a shared login skin and repeat
`--bot-skin TestBot2=opponent.png` to give an exact bot name its own PNG.
The equivalent config entry is `Skin.ByBot`; other bots keep `Skin.Path`.
Skins use the global `--skin-slim` arm model and are validated before connecting.

## Write a test

```typescript
import { assertEventually, defineSuite } from "go-test-bds";

export const shrineSuite = defineSuite({
  name: "Shrines",
  tests: [
    {
      name: "using the orb on a frozen shrine spawns its Pokémon",
      async run(ctx) {
        const shrine = { x: 2, y: 60, z: 0 };
        ctx.bot.player.dimension.setBlockType(shrine, "pack:custom_block");
        ctx.track(() =>
          ctx.bot.player.dimension.setBlockType(shrine, "minecraft:air"),
        );

        giveOrb(ctx.bot.player);
        await ctx.bot.interactWithBlock(shrine);

        await assertEventually(() => shrineHasSpawned(shrine), {
          timeoutMs: 10_000,
          description: "the shrine to spawn its Pokémon",
        });
      },
    },
  ],
});
```

Most addons talk through chained forms. Click by position and stop when the
server reaches a state you can observe, so a translation or a copy edit does
not break the test:

```typescript
await ctx.bot.clickThrough({
  until: () => getQuestStep(ctx.bot.player) === "accepted",
  description: "the quest to be accepted",
});
```

`bot.closeForm()` dismisses whatever is open (action, modal, or custom).

`bot.getForm()` and `bot.waitForForm()` return the menu or modal body in
`OpenForm.body`. Like the title, it preserves translated rawtext JSON so the
addon can assert the received translation keys and arguments. Custom form
elements remain in `OpenForm.content`.

To time a transition, read a compact receipt before clicking. The bot records
the response write and the next form packet read on the same monotonic clock,
before its tick queue and JSON decoding. This includes the network and server,
excludes the status reply, and cannot measure client rendering. A canceled,
failed or mismatched submission fails the timed read. Use the full form to
check which screen arrived.

```ts
const current = await bot.waitForFormReceipt();
await bot.clickButton("Next");
const next = await bot.waitForFormReceipt(current.sequence);
const page = await bot.waitForForm();
assertEquals(page.title, "Page 2");
assertEquals(next.buttonCount, page.buttons?.length);
```

## Run it

Start the bot against BDS, not against a proxy:

```bash
go run . --address 127.0.0.1:19134 --name "Test Bot" --bots 1
```

For a NetherNet server such as BDS 26.70, pass its HTTP signaling URL
(`--address http://127.0.0.1:19132`). A plain `host:port` still uses RakNet.

Flags win, then environment (`GOTESTBDS_ADDRESS`, `GOTESTBDS_BOT_NAME`,
`GOTESTBDS_BOTS`, `GOTESTBDS_LOG_LEVEL`), then `config.toml`.

Item clicks use `auth-input` by default for BDS. For servers that accept air/block
clicks only through the legacy inventory handler (for example Dragonfly 0.11.6),
set `--item-interaction-transport inventory-transaction`. The equivalent environment
variable is `GOTESTBDS_ITEM_INTERACTION_TRANSPORT`; the TOML key is
`ItemInteractionTransport` under `[Network]`. The Go API exposes
`Test.ItemInteractionTransport` and `Actor.SetItemInteractionTransport` with the
`actor.ItemInteractionAuthInput` / `actor.ItemInteractionInventoryTransaction`
constants. This is an explicit per-session setting: server addresses, resource
packs, and authoritative-inventory flags do not select it automatically. Both
modes send each click once and preserve queued action order. Entity interactions
and item releases retain their standalone inventory-transaction encoding.

Install the SDK in the addon:

```bash
npm i github:smell-of-curry/go-test-bds
```

Wait for the join, then run the suite:

```typescript
import { Bot, runSuites } from "go-test-bds";

const bot = await Bot.waitForJoin("Test Bot", { timeoutMs: 60_000 });
const result = await runSuites([shrineSuite], { bots: [bot] });
```

Fire that from a script event:

```
scriptevent yourns:run {"runId":"ci-123"}
```

### What you can ask the bot to do

| Act                                                            | Observe                                    |
| -------------------------------------------------------------- | ------------------------------------------ |
| Chat, run a command, jump, sneak, hold movement                | Position, dimension, rotation (`getState`) |
| Path to a block, look at a block, entity, or point             | The block the client has (`getBlock`)      |
| Break, place, interact with a block or entity, attack          | Nearby entities                            |
| Open inventory transactions, change the held slot              | Inventory, including a forced resync       |
| Wait for a form, click by text or index, walk a chain, dismiss | The open form, recent chat                 |

Anything the wrapper does not cover yet is still reachable with `runAction` /
`runActionForData`. Instruction parameter types are generated from the Go
structs (`npm run generate:types`), so the two sides cannot drift.

## What the client is actually told

An observation is only as good as what BDS pushes.

- **Blocks** arrive. With `block-network-ids-are-hashes` (the BDS default) a
  chunk palette holds hashes, and chunks arrive through sub-chunk requests. The
  bot handles both, plus `UpdateSubChunkBlocks` for edits the server makes
  itself.
- **Inventory does not.** A Script API write (`Container.setItem`, `addItem`,
  `swapItems`, `EntityEquippable.setEquipment`) leaves the client's copy stale,
  and no client action forces a refresh. Only a real inventory transaction,
  such as `/give` or `/replaceitem`, resyncs the window, and it resyncs all of
  it. `Bot.getInventory` forces one server-side (a marker item, added and
  cleared) before reading. Pass `{ sync: false }` to read the stale copy on
  purpose. That is how you assert what the client has _not_ been told.

## Check title delivery

`bot.getTitle()` returns the latest raw `SetTitle` state including subtitle,
action bar, fade timings, a mutation sequence and the bot tick of the read.
The sequence resets on reconnect. The snapshot remains available after the
text would have faded. A new sequence and the expected text establish packet
delivery, not whether a HUD rendered it.

```typescript
const before = await ctx.bot.getTitle();
ctx.track(() => ctx.bot.player.onScreenDisplay.setActionBar(""));
ctx.bot.player.onScreenDisplay.setActionBar("Ready");
await assertEventually(
  async () => {
    const after = await ctx.bot.getTitle();
    return (
      after.sequence > before.sequence && after.actionBar.includes("Ready")
    );
  },
  { description: "the client to receive the Ready action bar" },
);
```

## Report to CI

`StructuredReporter` writes one JSON object per event, prefixed `[GOTESTBDS]`:

```
[GOTESTBDS]{"kind":"testEnd","suite":"Shrines","name":"...","status":"passed","durationMs":812}
[GOTESTBDS]{"kind":"runEnd","runId":"ci-123","totals":{"total":1,"passed":1,"failed":0,"skipped":0}}
```

Whatever supervises BDS tails stdout and decides the build. No log scraping.

| Module        | Role                                                                                     |
| ------------- | ---------------------------------------------------------------------------------------- |
| `bot.ts`      | Actions and observations                                                                 |
| `runner.ts`   | Suites, timeouts, tag filters, hooks, `ctx.track`                                        |
| `assert.ts`   | `assertNearPosition`, `assertBlockAt`, `assertEventually`, and the usual equality checks |
| `wait.ts`     | `waitFor`, `waitForValue`, `retry`, `sleep`. Timeouts name what they were waiting for    |
| `reporter.ts` | `ConsoleReporter` for humans, `StructuredReporter` for CI                                |
| `protocol.ts` | The chat envelope, if you are building your own client                                   |

You should not build that envelope by hand. Use `Bot`.

## Migrating from the viewer

This is a breaking change. Pin the TypeScript dependency and bot executable to
the same revision. Before switching a consumer, make these changes.

- Remove `--viewer*`, `--title-token-prefix`, `--record` and `--shadow-*` from
  launch commands. Remove active recording, viewer and shadow settings from
  configuration and the corresponding `GOTESTBDS_*` environment variables.
  Old files with capture disabled remain readable. Active legacy modes
  produce a startup error to prevent accidentally running an ordinary bot.
- Replace `ctx.screenshot`, `bot.screenshot`, `bot.viewerMark`,
  `bot.pullArtifacts` and `bot.hoverFormButton` with explicit checkpoints
  in a real-client test. A native frame needs its own player, time, fixture
  and build identity. Keep the existing packet and server assertions.
- Remove hover options from form clicks. The legacy `hover: false` opt-out
  remains accepted. Requesting a visual hover fails before sending a click.
- The Go viewer, shadow proxy, resource asset manager, pack appearance
  helpers, capture and film commands are retired. Existing recordings
  depend on the matching historical source and pack versions. Export
  anything you need before switching. Keep recordings private.
- The CLI declines resource pack downloads. Test pack offers, downloads,
  appearance and input on a real Minecraft client. The bot still decodes
  custom block definitions supplied by the server for movement and mining.

## License

[ISC](https://www.isc.org/licenses/).
