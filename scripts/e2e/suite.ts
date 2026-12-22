import { ItemStack, world } from "@minecraft/server";
import { ActionFormData, MessageFormData } from "@minecraft/server-ui";
import {
  assert,
  assertContains,
  assertDefined,
  assertEquals,
  assertEventually,
  assertNearPosition,
  Bot,
  defineSuite,
  runAction,
  seconds,
  type TestSuite,
} from "../index";

/** Name of the first bot. Must match the Go binary `--name` / GOTESTBDS_BOT_NAME. */
export const BOT_NAME = "TestBot";

/**
 * Protocol smoke suite exercised by the CI fixture pack against a live BDS.
 *
 * Checks Script API outcomes and packets independently observed by the bot.
 */
export const protocolSuite: TestSuite = defineSuite({
  name: "protocol",
  timeoutMs: seconds(60),
  tests: [
    {
      name: "bot name matches the expected offline identity",
      run(ctx) {
        assertEquals(ctx.bot.name, BOT_NAME, "bot display name");
        assert(ctx.bot.isConnected, "bot should still be connected");
      },
    },
    {
      name: "chat round-trips into server chatSend",
      async run(ctx) {
        const message = `e2e-ping-${ctx.runId}`;
        let seen = false;

        const sub = world.beforeEvents.chatSend.subscribe((event) => {
          if (event.sender.id !== ctx.bot.player.id) return;
          if (event.message !== message) return;
          seen = true;
        });
        ctx.track(() => world.beforeEvents.chatSend.unsubscribe(sub));

        await ctx.bot.chat(message);
        await assertEventually(() => seen, {
          timeoutMs: seconds(15),
          description: `chatSend to observe "${message}"`,
        });
      },
    },
    {
      name: "server teleport moves the player as Script API sees it",
      async run(ctx) {
        const before = ctx.bot.player.location;
        const dest = {
          x: Math.floor(before.x) + 8.5,
          y: before.y,
          z: Math.floor(before.z) + 8.5,
        };
        ctx.bot.player.teleport(dest);
        await assertEventually(
          () => {
            try {
              assertNearPosition(ctx.bot.player.location, dest, 1.5);
              return true;
            } catch {
              return false;
            }
          },
          {
            timeoutMs: seconds(10),
            description: "player location to match teleport destination",
          },
        );
      },
    },
    {
      name: "action form opens and clickFormButton answers it",
      async run(ctx) {
        const form = new ActionFormData()
          .title("GoTestBDS E2E")
          .body("Click Confirm so the protocol path is covered.")
          .button("Confirm")
          .button("Cancel");

        // Show without awaiting — the bot must answer before show() resolves.
        const shown = form.show(ctx.bot.player);
        const before = await ctx.bot.waitForFormReceipt(0, seconds(15));
        assertEquals(before.buttonCount, 2, "first receipt button count");
        assert(before.bytes > 0, "first receipt includes a payload size");
        assert(before.elapsedMs === undefined, "initial receipt has no timing");
        const open = await ctx.bot.waitForForm(seconds(15));
        assertContains(open.title, "GoTestBDS E2E", "open form title");
        const clicked = await ctx.bot.clickButton("Confirm");
        assertEquals(clicked.text, "Confirm", "clicked button label");

        const response = await shown;
        assert(!response.canceled, "form response should not be canceled");
        assertEquals(response.selection, 0, "Confirm is button index 0");

        const next = new ActionFormData()
          .title("Confirmed")
          .button("Done")
          .show(ctx.bot.player);
        const after = await ctx.bot.waitForFormReceipt(
          before.sequence,
          seconds(15),
        );
        assertEquals(after.sequence, before.sequence + 1, "next form sequence");
        assertDefined(after.elapsedMs, "bot measured the transition");
        assert(after.elapsedMs >= 0, "bot measured a nonnegative duration");
        assertEquals(after.buttonCount, 1, "second receipt button count");
        const confirmation = await ctx.bot.waitForForm(seconds(15));
        assertContains(
          confirmation.title,
          "Confirmed",
          "receipt leaves the form open",
        );
        await ctx.bot.closeForm();
        await next;

        assertEquals(await ctx.bot.getForm(), null, "closed form left the bot");
      },
    },
    {
      name: "each bot receives only its own private title and action bar",
      async run(ctx) {
        await Promise.all(
          ctx.bots.map(async (bot) => {
            const display = bot.player.onScreenDisplay;
            const before = await bot.getTitle();
            const title = "Protocol title [" + bot.name + "]";
            const bar = "Protocol action bar [" + bot.name + "]";
            ctx.track(() => {
              display.setTitle("");
              display.setActionBar("");
            });
            display.setTitle(title);
            display.setActionBar(bar);
            await assertEventually(
              async () => {
                const after = await bot.getTitle();
                return (
                  after.sequence > before.sequence &&
                  after.title.includes(title) &&
                  after.actionBar.includes(bar)
                );
              },
              {
                timeoutMs: seconds(15),
                description: "private SetTitle packets for " + bot.name,
              },
            );
          }),
        );
      },
    },
    {
      name: "a block the server places reaches the bot",
      async run(ctx) {
        const state = await ctx.bot.getState();
        const pos = {
          x: Math.floor(state.position.x),
          y: Math.floor(state.position.y) - 1,
          z: Math.floor(state.position.z),
        };

        const dimension = ctx.bot.player.dimension;
        const before = dimension.getBlock(pos);
        assertDefined(before, "server should see the block below the bot");
        const restore = before.typeId;
        ctx.track(() => dimension.getBlock(pos)?.setType(restore));

        dimension.getBlock(pos)?.setType("minecraft:gold_block");
        await assertEventually(
          async () => (await ctx.bot.getBlock(pos)).name.includes("gold_block"),
          {
            timeoutMs: seconds(15),
            description: "the placed gold block to reach the bot",
          },
        );

        await ctx.bot.lookAt(pos);
      },
    },
    {
      name: "an item the server gives reaches the bot inventory",
      async run(ctx) {
        const inventory = ctx.bot.player.getComponent("minecraft:inventory");
        assertDefined(inventory, "player should have an inventory");
        const container = inventory.container;
        assertDefined(container, "inventory should have a container");
        ctx.track(() => container.clearAll());

        container.clearAll();
        container.setItem(0, new ItemStack("minecraft:diamond", 5));

        // The client is told nothing about a script write; getInventory forces
        // the resync that a real inventory transaction would have caused.
        const stale = await ctx.bot.getInventory({ sync: false });
        assert(
          stale.items.length === 0,
          "BDS is not expected to push script inventory writes on its own",
        );

        const synced = await ctx.bot.getInventory();
        assert(
          synced.items.some(
            (item) => item.name.includes("diamond") && item.count === 5,
          ),
          `bot should see 5 diamonds, saw ${JSON.stringify(synced.items)}`,
        );
      },
    },
    {
      name: "dismissForm closes an open action form",
      async run(ctx) {
        const form = new ActionFormData()
          .title("GoTestBDS Dismiss")
          .body("This form should be closed without a selection.")
          .button("Leave me");

        const shown = form.show(ctx.bot.player);
        await ctx.bot.waitForForm(seconds(15));
        await ctx.bot.closeForm();

        const response = await shown;
        assert(response.canceled, "dismissed form should report canceled");
      },
    },
    {
      name: "dismissForm closes an open modal form",
      async run(ctx) {
        const form = new MessageFormData()
          .title("GoTestBDS Modal Dismiss")
          .body("Modal should dismiss without a button press.")
          .button1("Yes")
          .button2("No");

        const shown = form.show(ctx.bot.player);
        await ctx.bot.waitForForm(seconds(15));
        await ctx.bot.dismissForm();

        const response = await shown;
        assert(response.canceled, "dismissed modal should report canceled");
      },
    },
    {
      name: "intentional rejoin replaces the old player session",
      timeoutMs: seconds(100),
      async run(ctx) {
        const original = ctx.bot;
        const name = original.name;
        await runAction(
          original.player,
          "rejoin",
          { delay: 1 },
          { timeoutMs: seconds(15) },
        );
        await assertEventually(() => !original.isConnected, {
          timeoutMs: seconds(30),
          description: "the original player connection to close",
        });

        const returned = await Bot.waitForJoin(name, {
          timeoutMs: seconds(45),
        });
        ctx.bots[0] = returned;
        const state = await returned.getState({ timeoutMs: seconds(15) });
        assertDefined(state.position, "the replacement client answers actions");
      },
    },
  ],
});
