import { expect, test } from "@playwright/test";

import { geometryLookupFor } from "../src/geometry/lookup";
import { AssetClient } from "../src/terrain/assetClient";
import { BlockGeometryCache } from "../src/terrain/customGeometry";

function model(identifier: string) {
  return {
    description: { identifier, texture_width: 16, texture_height: 16 },
    bones: [
      {
        name: "root",
        pivot: [0, 0, 0],
        cubes: [{ origin: [-8, 0, -8], size: [16, 16, 16], uv: [0, 0] }],
      },
    ],
  };
}

function document(...geometries: ReturnType<typeof model>[]) {
  return { "minecraft:geometry": geometries };
}

function response(data: unknown, status = 200): Response {
  return new Response(JSON.stringify(data), { status });
}

test("missing candidate paths are resolved locally without HTTP 404 storms", async () => {
  const initial = globalThis.fetch;
  const urls: string[] = [];
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const path = new URL(String(input)).pathname;
    urls.push(path);
    if (path === "/packs/index")
      return response({ "textures/known.png": "core" });
    if (path === "/asset/textures/known.png") return response({ exists: true });
    return response({}, 404);
  }) as typeof fetch;
  try {
    const client = new AssetClient("http://fixture");
    const absent = Array.from({ length: 200 }, (_, i) =>
      client.fetchImage(`textures/not-shipped-${i}`),
    );
    expect((await Promise.all(absent)).every((value) => value === null)).toBe(
      true,
    );
    expect(await client.fetchJson("textures/known.png")).toEqual({
      exists: true,
    });
    expect(urls).toEqual(["/packs/index", "/asset/textures/known.png"]);
  } finally {
    globalThis.fetch = initial;
  }
});

test("parallel block and entity lookup awaits the same complete model index", async () => {
  const initial = globalThis.fetch;
  const urls: string[] = [];
  let release!: () => void;
  let scanStarted!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const started = new Promise<void>((resolve) => {
    scanStarted = resolve;
  });
  const combined = "models/entity/combined.geo.json";
  const nested = "models/blocks/berries/aguav/stage_3.json";
  const misleading = "models/blocks/apricorn_stage_1.geo.json";
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const path = new URL(String(input)).pathname;
    urls.push(path);
    if (path === "/packs/index")
      return response({
        [combined]: "core",
        [nested]: "core",
        [misleading]: "core",
      });
    if (path === `/asset/${combined}`) {
      scanStarted();
      await gate;
      return response(
        document(model("geometry.apricorn_stage_1"), model("geometry.plushy")),
      );
    }
    if (path === `/asset/${nested}`)
      return response(document(model("geometry.aguav_berry_stage_3")));
    if (path === `/asset/${misleading}`)
      return response(document(model("geometry.different_block")));
    return response({}, 404);
  }) as typeof fetch;
  try {
    const client = new AssetClient("http://fixture");
    const blocks = new BlockGeometryCache(client);
    const lookups = [
      blocks.ensure("geometry.apricorn_stage_1"),
      blocks.ensure("geometry.aguav_berry_stage_3"),
      geometryLookupFor(client).resolve("geometry.plushy", []),
    ];
    await started;
    // Join another caller while the first scan is still blocked.
    const joining = blocks.ensure("geometry.plushy");
    release();
    const [apricorn, aguav, entity] = await Promise.all(lookups);
    expect(apricorn?.geometry.description.identifier).toBe(
      "geometry.apricorn_stage_1",
    );
    expect(aguav?.geometry.description.identifier).toBe(
      "geometry.aguav_berry_stage_3",
    );
    expect(entity).not.toBeNull();
    expect((await joining)?.geometry.description.identifier).toBe(
      "geometry.plushy",
    );
    expect(urls.filter((path) => path === `/asset/${combined}`)).toHaveLength(
      1,
    );
    expect(urls.filter((path) => path === `/asset/${nested}`)).toHaveLength(1);
    expect(urls).toHaveLength(4);
  } finally {
    release();
    globalThis.fetch = initial;
  }
});
