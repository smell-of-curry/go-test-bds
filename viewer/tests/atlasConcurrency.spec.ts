import { expect, test } from "@playwright/test";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

test("terrain tile loads overlap within a bound and publish in authored order", async ({
  page,
}) => {
  const server = await createServer({
    root: fileURLToPath(new URL("..", import.meta.url)),
    server: { host: "127.0.0.1", port: 0, hmr: false },
  });
  await server.listen();
  try {
    await page.goto(server.resolvedUrls!.local[0]!, {
      waitUntil: "domcontentloaded",
    });
    const got = await page.evaluate(async () => {
      const atlasModule = "/src/terrain/atlas.ts";
      const { buildTerrainAtlas } = await import(atlasModule);
      const makeBitmap = async (color: string): Promise<ImageBitmap> => {
        const canvas = new OffscreenCanvas(16, 16);
        const ctx = canvas.getContext("2d")!;
        ctx.fillStyle = color;
        ctx.fillRect(0, 0, 16, 16);
        return createImageBitmap(canvas);
      };
      const variant = await makeBitmap("#ff0000");
      const fallback = await makeBitmap("#00ff00");
      const animated = await makeBitmap("#0000ff");
      const staticImage = await makeBitmap("#ffff00");
      const ordinary = await makeBitmap("#112233");
      const overlay = new OffscreenCanvas(16, 16);
      const overlayCtx = overlay.getContext("2d")!;
      overlayCtx.fillStyle = "#abcdef";
      overlayCtx.fillRect(0, 0, 8, 16);
      const overlayPng = await (
        await overlay.convertToBlob({ type: "image/png" })
      ).arrayBuffer();
      let active = 0;
      let peak = 0;
      const completed: string[] = [];
      const calls: string[] = [];
      const client = {
        async fetchImage(path: string): Promise<ImageBitmap | null> {
          active++;
          peak = Math.max(peak, active);
          calls.push(path);
          // Deliberately invert completion order; this must not alter tile order.
          await new Promise<void>((resolve) =>
            setTimeout(resolve, path.includes("slow-first") ? 60 : 1),
          );
          active--;
          completed.push(path);
          if (path.endsWith("/variant_src")) return variant;
          if (path.endsWith("/missing_src")) return null;
          if (path.endsWith("/fallbackTile")) return fallback;
          if (path.endsWith("/anim_src")) return animated;
          if (path.endsWith("/static_src")) return staticImage;
          return ordinary;
        },
        async fetchBytes(path: string): Promise<ArrayBuffer | null> {
          return path.endsWith("/overlay_tile.png") ? overlayPng : null;
        },
      };
      const names = [
        "slow-first",
        "fast-second",
        "variant#0",
        "variant",
        "fallbackTile",
        "animated",
        "overlayTile",
        ...Array.from({ length: 20 }, (_, index) => `tile_${index}`),
      ];
      const atlas = await buildTerrainAtlas(client, names, {
        terrain: {
          variant: {
            paths: [{ path: "textures/blocks/variant_src", weight: 1 }],
          },
          fallbackTile: {
            paths: [{ path: "textures/blocks/missing_src", weight: 1 }],
          },
          animated: {
            paths: [{ path: "textures/blocks/static_src", weight: 1 }],
          },
          overlayTile: {
            paths: [
              {
                path: "textures/blocks/overlay_tile",
                weight: 1,
                overlay: true,
              },
            ],
          },
        },
        flipbooks: [
          {
            atlasTile: "animated",
            flipbookTexture: "textures/blocks/anim_src",
            frames: null,
            ticksPerFrame: 1,
            blendFrames: false,
          },
        ],
      });
      const location = (id: string) => {
        const rect = atlas.rectOf(id);
        return rect.y * atlas.width + rect.x;
      };
      const ctx = atlas.canvas.getContext("2d")!;
      const pixel = (id: string) => {
        const rect = atlas.rectOf(id);
        return Array.from(ctx.getImageData(rect.x, rect.y, 1, 1).data);
      };
      return {
        peak,
        firstFinishesAfterSecond:
          completed.indexOf("textures/blocks/slow-first") >
          completed.indexOf("textures/blocks/fast-second"),
        firstPlacedBeforeSecond:
          location("slow-first") < location("fast-second"),
        variantPlacedBeforeAlias: location("variant#0") < location("variant"),
        variant: pixel("variant"),
        fallback: pixel("fallbackTile"),
        missingVariant: atlas.has("fallbackTile#0"),
        animated: pixel("animated"),
        staticVariant: pixel("animated#0"),
        overlay: atlas.has("overlayTile#overlay"),
        fallbackTriedAfterMissing:
          calls.indexOf("textures/blocks/fallbackTile") >
          calls.indexOf("textures/blocks/missing_src"),
      };
    });
    expect(got.peak).toBeGreaterThan(1);
    expect(got.peak).toBeLessThanOrEqual(8);
    expect(got.firstFinishesAfterSecond).toBe(true);
    expect(got.firstPlacedBeforeSecond).toBe(true);
    expect(got.variantPlacedBeforeAlias).toBe(true);
    expect(got.variant).toEqual([255, 0, 0, 255]);
    expect(got.fallback).toEqual([0, 255, 0, 255]);
    expect(got.missingVariant).toBe(false);
    expect(got.animated).toEqual([0, 0, 255, 255]);
    expect(got.staticVariant).toEqual([255, 255, 0, 255]);
    expect(got.overlay).toBe(true);
    expect(got.fallbackTriedAfterMissing).toBe(true);
  } finally {
    const closing = server.close();
    server.httpServer?.closeAllConnections();
    await Promise.all([closing, page.close().catch(() => undefined)]);
  }
});
