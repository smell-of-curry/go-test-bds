import { expect, test } from "@playwright/test";
import { AssetClient } from "../src/terrain/assetClient";

test("layer inventories skip explicit absences without dropping overridden or unknown lower layers", async () => {
  const initial = globalThis.fetch;
  const urls: string[] = [];
  const response = (value: unknown, status = 200) =>
    new Response(JSON.stringify(value), { status });
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const path = new URL(String(input)).pathname;
    urls.push(path);
    if (path === "/packs") {
      return response([
        {
          id: "top",
          priority: 4,
          layerFiles: { "blocks.json": true, "texts/en_us.lang": false },
        },
        {
          id: "empty",
          priority: 1,
          layerFiles: { "blocks.json": false, "texts/en_us.lang": false },
        },
        {
          id: "base",
          priority: 0,
          layerFiles: { "blocks.json": true, "texts/en_US.lang": true },
        },
        { id: "legacy", priority: 2 },
        {
          id: "partial",
          priority: 3,
          layerFiles: { "textures/terrain_texture.json": false },
        },
      ]);
    }
    if (path === "/pack/base/blocks.json")
      return response({ base: 1, shared: "base" });
    if (path === "/pack/top/blocks.json") return response({ shared: "top" });
    if (path === "/pack/partial/blocks.json") return response({ partial: 1 });
    if (path === "/pack/base/texts/en_us.lang") return new Response("key=base");
    if (path === "/pack/partial/texts/en_us.lang")
      return new Response("key=partial");
    return response({}, 404);
  }) as typeof fetch;
  try {
    const client = new AssetClient("http://fixture");
    const layers = await client.fetchJsonLayers("blocks.json");
    expect(layers).toEqual([
      { base: 1, shared: "base" },
      { partial: 1 },
      { shared: "top" },
    ]);
    expect(urls).toEqual([
      "/packs",
      "/pack/base/blocks.json",
      "/pack/legacy/blocks.json",
      "/pack/partial/blocks.json",
      "/pack/top/blocks.json",
    ]);
    expect(await client.fetchPackText("base", "texts/en_US.lang")).toBe(
      "key=base",
    );
    expect(await client.fetchPackText("top", "texts/en_US.lang")).toBeNull();
    expect(await client.fetchPackText("partial", "texts/en_US.lang")).toBe(
      "key=partial",
    );
    expect(urls.slice(-2)).toEqual([
      "/pack/base/texts/en_us.lang",
      "/pack/partial/texts/en_us.lang",
    ]);

    // A caller with no current descriptors retains the old direct HTTP path.
    client.clear();
    expect(await client.fetchPackText("empty", "texts/en_US.lang")).toBeNull();
    expect(urls.at(-1)).toBe("/pack/empty/texts/en_us.lang");
  } finally {
    globalThis.fetch = initial;
  }
});
