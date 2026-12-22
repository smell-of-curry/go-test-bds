import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it } from "node:test";
import type { Player } from "@minecraft/server";
import { Bot } from "../../bot";
import {
  cancelAllInstructions,
  InstructionError,
  runAction,
} from "../../client";
import { Bot } from "../../bot";
import { INSTRUCTION_PREFIX, msToTicks, STATUS_PREFIX } from "../../protocol";
import {
  advanceTicks,
  createFakePlayer,
  dispatchChatSend,
  driveUntil,
  type FakePlayer,
  resetFakeSystem,
  world,
} from "../fixtures/minecraftServer";

/**
 * Replies to the latest instruction the fake bot recorded.
 *
 * @param bot The fake bot that received the instruction.
 * @param status Status kind to report.
 * @param extras Optional id override, message, or data.
 */
function replyToLatest(
  bot: FakePlayer,
  status: "success" | "error",
  extras: { id?: string; message?: string; data?: unknown } = {},
): void {
  const raw = bot.messages[bot.messages.length - 1];
  assert.ok(raw, "expected an instruction to have been sent");
  const request = JSON.parse(raw.slice(INSTRUCTION_PREFIX.length)) as {
    id: string;
  };
  dispatchChatSend(
    bot,
    STATUS_PREFIX +
      JSON.stringify({
        id: extras.id ?? request.id,
        status,
        message: extras.message,
        data: extras.data,
      }),
  );
}

describe("client", () => {
  let bot: FakePlayer;

  beforeEach(() => {
    resetFakeSystem();
    cancelAllInstructions("test reset");
    bot = createFakePlayer("Alpha");
    bot.messages.length = 0;
  });

  afterEach(() => {
    cancelAllInstructions("test teardown");
    resetFakeSystem();
  });

  it("uses one client instruction per click without a visual preflight", async () => {
    const client = new Bot(bot as unknown as Player);
    const pending = client.clickButton("Confirm");
    assert.equal(bot.messages.length, 1);
    const request = JSON.parse(
      bot.messages[0].slice(INSTRUCTION_PREFIX.length),
    );
    assert.equal(request.action, "clickFormButton");
    const answer = { text: "Confirm", index: 2 };
    replyToLatest(bot, "success", { data: answer });
    assert.deepEqual(await pending, answer);

    const byIndex = client.clickButtonAt(2, { hover: false });
    assert.equal(bot.messages.length, 2);
    replyToLatest(bot, "success", { data: answer });
    assert.deepEqual(await byIndex, answer);
  });

  it("rejects visual click options before acting", async () => {
    const client = new Bot(bot as unknown as Player);
    await assert.rejects(
      client.clickButton("Confirm", { hover: true }),
      /real game client/,
    );
    await assert.rejects(
      client.clickButtonAt(0, { hover: true }),
      /real game client/,
    );
    await assert.rejects(
      client.clickThrough({ until: () => true, hover: true }),
      /real game client/,
    );
    assert.equal(bot.messages.length, 0);
  });

  it("observes raw title packets independently of the client UI", async () => {
    const client = new Bot(bot as unknown as Player);
    const pending = client.getTitle();
    const request = JSON.parse(
      bot.messages[0].slice(INSTRUCTION_PREFIX.length),
    );
    assert.equal(request.action, "getTitle");
    const data = {
      title: JSON.stringify({ rawtext: [{ translate: "test.title" }] }),
      subtitle: "sub",
      actionBar: "a",
      fadeInTicks: 1,
      stayTicks: 20,
      fadeOutTicks: 4,
      sequence: 7,
      tick: 90,
    };
    replyToLatest(bot, "success", { data });
    assert.deepEqual(await pending, data);
  });

  it("records an entire rejoin between two polls and releases both subscriptions", async () => {
    const original = new Bot(bot as unknown as Player);
    const other = createFakePlayer("Other");
    const returned = createFakePlayer(bot.name, bot.id);
    const { playerLeave, playerSpawn } = world.afterEvents;
    const result = original.rejoin();
    replyToLatest(bot, "success");
    playerLeave.dispatch({ playerId: other.id, playerName: other.name });
    playerSpawn.dispatch({ player: returned, initialSpawn: true });
    playerLeave.dispatch({ playerId: bot.id, playerName: bot.name });
    playerSpawn.dispatch({ player: other, initialSpawn: true });
    playerSpawn.dispatch({ player: bot, initialSpawn: false });
    playerSpawn.dispatch({ player: returned, initialSpawn: true });
    const fresh = await driveUntil(result, 30);
    assert.equal(fresh.player, returned);
    assert.equal(playerSpawn.size, 0);
    assert.equal(playerLeave.size, 0);
  });

  it("rejects a respawn or another client's join and cleans up on timeout", async () => {
    const result = new Bot(bot as unknown as Player).rejoin({
      joinTimeoutMs: 250,
    });
    replyToLatest(bot, "success");
    const { playerLeave, playerSpawn } = world.afterEvents;
    playerSpawn.dispatch({ player: bot, initialSpawn: true });
    playerLeave.dispatch({ playerId: bot.id, playerName: bot.name });
    playerSpawn.dispatch({ player: bot, initialSpawn: false });
    playerSpawn.dispatch({
      player: createFakePlayer("Other"),
      initialSpawn: true,
    });
    await assert.rejects(driveUntil(result, 50), /replacement initial spawn/);
    assert.equal(playerSpawn.size, 0);
    assert.equal(playerLeave.size, 0);
  });

  it("does not time out again after an instruction cannot be sent", async () => {
    const disconnected = new Error("invalid player after rejoin");
    const stale = {
      ...bot,
      sendMessage() {
        throw disconnected;
      },
    };
    const live = runAction(bot as unknown as Player, "chat", {
      message: "active",
    });
    await assert.rejects(
      runAction(stale as unknown as Player, "pullArtifacts", {}),
      (error) => error === disconnected,
    );
    replyToLatest(bot, "success");
    assert.equal((await live).status, "success");
    advanceTicks(msToTicks(20_000) + 11);
    await new Promise<void>((resolve) => setImmediate(resolve));
  });

  it("resolves concurrent in-flight requests by id", async () => {
    const first = runAction(bot as unknown as Player, "chat", {
      message: "one",
    });
    const second = runAction(bot as unknown as Player, "chat", {
      message: "two",
    });

    assert.equal(bot.messages.length, 2);
    const id1 = JSON.parse(bot.messages[0].slice(INSTRUCTION_PREFIX.length))
      .id as string;
    const id2 = JSON.parse(bot.messages[1].slice(INSTRUCTION_PREFIX.length))
      .id as string;
    assert.notEqual(id1, id2);

    // Reply out of order: second first, then first.
    dispatchChatSend(
      bot,
      STATUS_PREFIX +
        JSON.stringify({ id: id2, status: "success", data: { n: 2 } }),
    );
    dispatchChatSend(
      bot,
      STATUS_PREFIX +
        JSON.stringify({ id: id1, status: "success", data: { n: 1 } }),
    );

    const [a, b] = await Promise.all([first, second]);
    assert.deepEqual(a.data, { n: 1 });
    assert.deepEqual(b.data, { n: 2 });
  });

  it("ignores a STATUS reply whose id belongs to a different request", async () => {
    const pending = runAction(bot as unknown as Player, "chat", {
      message: "stay",
    });
    const realId = JSON.parse(bot.messages[0].slice(INSTRUCTION_PREFIX.length))
      .id as string;

    dispatchChatSend(
      bot,
      STATUS_PREFIX +
        JSON.stringify({ id: "not-the-right-id", status: "success" }),
    );

    // Still pending — a wrong-id success must not settle it.
    let settled = false;
    void pending.then(
      () => {
        settled = true;
      },
      () => {
        settled = true;
      },
    );
    await Promise.resolve();
    assert.equal(settled, false);

    dispatchChatSend(
      bot,
      STATUS_PREFIX + JSON.stringify({ id: realId, status: "success" }),
    );
    const envelope = await pending;
    assert.equal(envelope.status, "success");
    assert.equal(settled, true);
  });

  it("rejects when the bot reports an error status", async () => {
    const pending = runAction(bot as unknown as Player, "jump", {});
    replyToLatest(bot, "error", { message: "cannot jump here" });

    await assert.rejects(pending, (error: unknown) => {
      assert.ok(error instanceof InstructionError);
      assert.equal(error.action, "jump");
      assert.equal(error.status, "error");
      assert.match(error.message, /cannot jump here/);
      return true;
    });
  });

  it("rejects with a useful timeout when the bot never replies", async () => {
    const timeoutMs = 1000;
    const pending = runAction(
      bot as unknown as Player,
      "chat",
      { message: "ghost" },
      { timeoutMs },
    );

    // Addon-side deadline is bot timeout + 10 tick grace (see client.ts).
    const ticksNeeded = msToTicks(timeoutMs) + 10;
    await assert.rejects(
      driveUntil(pending, ticksNeeded + 5),
      (error: unknown) => {
        assert.ok(error instanceof InstructionError);
        assert.equal(error.status, "timeout");
        assert.match(error.message, /did not report a status within 1000ms/);
        return true;
      },
    );
  });

  it("cancels the chat event for STATUS replies", () => {
    // Ensure the shared listener is installed.
    void runAction(bot as unknown as Player, "chat", { message: "ping" });
    const requestId = JSON.parse(
      bot.messages[0].slice(INSTRUCTION_PREFIX.length),
    ).id as string;
    const event = dispatchChatSend(
      bot,
      STATUS_PREFIX + JSON.stringify({ id: requestId, status: "success" }),
    );
    assert.equal(event.cancel, true);
  });
});
