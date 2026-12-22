import assert from "node:assert/strict";
import { test } from "node:test";

import { MissingAssetResponses } from "./assetMisses";

test("asset miss diagnostics retain only own normalized pack-relative paths", () => {
  const misses = new MissingAssetResponses(
    "https://viewer.example/?credential=never-report",
  );
  misses.record(
    "https://viewer.example/pack/PACK-ID/texts/en_US.lang?token=secret",
    404,
  );
  misses.record(
    "https://viewer.example/pack/OTHER-ID/texts/EN_us.lang#private",
    404,
  );
  misses.record(
    "https://viewer.example/asset/textures/blocks/missing%5Ftile.png",
    404,
  );
  misses.record(
    "https://viewer.example/asset/textures/blocks/missing_tile.png",
    200,
  );
  misses.record(
    "https://elsewhere.example/asset/textures/blocks/missing.png",
    404,
  );
  misses.record("https://viewer.example/viewer.json?token=secret", 404);
  misses.record(
    "https://viewer.example/pack/PRIVATE-ID/textures/players/1234567890123456.png",
    404,
  );
  misses.record(
    "https://viewer.example/asset/textures/../../sensitive.png",
    404,
  );
  const summary = misses.summary();
  assert.deepEqual(summary, {
    asset404s: 4,
    otherOwn404s: 2,
    untrackedAsset404s: 1,
    paths: [
      { kind: "layer", path: "texts/en_us.lang", count: 2 },
      { kind: "asset", path: "textures/blocks/missing_tile.png", count: 1 },
    ],
  });
  const diagnostics = JSON.stringify(summary);
  assert.doesNotMatch(
    diagnostics,
    /viewer\.example|PACK-ID|OTHER-ID|PRIVATE-ID|token|secret|123456789/,
  );
});

test("bounded diagnostics preserve counts without logging unsafe segments", () => {
  const misses = new MissingAssetResponses("http://localhost:1234", 1);
  misses.record("http://localhost:1234/asset/textures/blocks/missing.png", 404);
  misses.record("http://localhost:1234/asset/textures/blocks/other.png", 404);
  misses.record("http://localhost:1234/asset/textures/blocks/missing.png", 404);
  misses.record(
    "http://localhost:1234/asset/textures/blocks/aabbccddeeff00112233445566778899.png",
    404,
  );
  misses.record(
    "http://localhost:1234/pack/123/textures/%2e%2e%2fPRIVATE.png",
    404,
  );
  assert.deepEqual(misses.summary(), {
    asset404s: 5,
    otherOwn404s: 0,
    untrackedAsset404s: 3,
    paths: [{ kind: "asset", path: "textures/blocks/missing.png", count: 2 }],
  });
});
