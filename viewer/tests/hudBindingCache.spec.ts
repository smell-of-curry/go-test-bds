import { expect, test } from "@playwright/test";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

test("display-only HUD hooks ignore chunk updates and refresh on visible inputs", async ({
  page,
}) => {
  const app = await createServer({
    root: fileURLToPath(new URL("..", import.meta.url)),
    server: { host: "127.0.0.1", port: 0, hmr: false },
  });
  await app.listen();
  try {
    await page.goto(app.resolvedUrls!.local[0]!, {
      waitUntil: "domcontentloaded",
    });
    const counts = await page.evaluate(async () => {
      const hudModule = "/src/ui/jsonui/hud.ts";
      const extensionModule = "/src/extensions/load.ts";
      const { createHudRenderer } = await import(hudModule);
      const { mergeViewerExtensions } = await import(extensionModule);
      const host = document.createElement("div");
      document.body.appendChild(host);
      const tree = {
        type: "panel",
        namespace: "hud",
        name: "root_panel",
        props: {},
        bindings: [],
        controls: [],
      };
      const resolver = {
        resolve: (_: string, n: string) =>
          n === "root_panel" ? tree : undefined,
      };
      let visits = 0;
      const hooks = { cacheDisplayBindings: true, onBind: () => visits++ };
      const render = (mods: unknown[]) =>
        createHudRenderer(resolver, host, {
          extension: mergeViewerExtensions(mods),
          assets: { textureUrl: (s: string) => s },
        });
      const hud = render([hooks]);
      const state = {
        titleTokens: new Map<string, string>(),
        ui: { title: "", subtitle: "", actionBar: "", form: null as unknown },
        vitals: null as unknown,
        actor: null,
        tick: 1,
      };
      hud.onFrame(state);
      const samples = [visits];
      for (let i = 0; i < 100; i++)
        hud.onFrame({ ...state, tick: ++state.tick });
      samples.push(visits);
      state.titleTokens.set("line", "updated");
      hud.onFrame(state);
      samples.push(visits);
      state.ui.actionBar = "next";
      hud.onFrame(state);
      samples.push(visits);
      state.ui.form = { type: "form", title: "choose", buttons: ["first"] };
      hud.onFrame(state);
      samples.push(visits);
      hud.onFrame(state, true);
      samples.push(visits);
      const live = render([hooks, { afterTree: () => {} }]);
      live.onFrame(state);
      live.onFrame(state);
      samples.push(visits);
      return samples;
    });
    expect(counts).toEqual([1, 1, 2, 3, 4, 5, 7]);
  } finally {
    await page.close().catch(() => undefined);
    app.httpServer?.closeAllConnections();
    await app.close();
  }
});
