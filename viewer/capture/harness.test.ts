import assert from "node:assert/strict";
import { test } from "node:test";
import { runInNewContext } from "node:vm";

import {
  captureReadyFrame,
  remainingCaptureMs,
  waitForStillsReadiness,
} from "./harness";

const ready = { schemaOk: true, tick: 7, framesReceived: 19, lastError: null };
const timeout = new Error("page.waitForFunction: Timeout 30000ms exceeded");
timeout.name = "TimeoutError";

function readinessPage(
  atDeadline: typeof ready | undefined,
  waitError?: Error,
) {
  const runInPage = (
    fn: (requireReady: boolean) => unknown,
    requireReady: boolean,
  ) =>
    runInNewContext(`(${fn.toString()})(requireReady)`, {
      window: { __viewer: atDeadline },
      requireReady,
    });

  return {
    async waitForFunction(
      fn: (requireReady: boolean) => unknown,
      requireReady: boolean,
      options: { polling?: number | "raf" },
    ) {
      assert.equal(requireReady, true);
      assert.equal(options.polling, 250);
      if (waitError) throw waitError;
      assert.equal(runInPage(fn, requireReady)?.tick, 7);
    },
    async evaluate(
      fn: (requireReady: boolean) => unknown,
      requireReady: boolean,
    ) {
      assert.equal(waitError, timeout);
      assert.equal(requireReady, false);
      return runInPage(fn, requireReady);
    },
  } as unknown as Parameters<typeof waitForStillsReadiness>[0];
}

test("stills readiness uses timer polling", async () => {
  await waitForStillsReadiness(readinessPage(ready), {
    warn: assert.fail,
    error: assert.fail,
  });
});

test("stills startup continues when a timeout diagnostic shows a ready viewer", async () => {
  const warnings: string[] = [];
  await waitForStillsReadiness(readinessPage(ready, timeout), {
    warn: (message) => warnings.push(message),
    error: assert.fail,
  });
  assert.equal(warnings.length, 1);
  assert.match(warnings[0], /"schemaOk":true,"tick":7/);
});

test("stills startup keeps failing when the viewer never became ready", async () => {
  for (const viewer of [
    undefined,
    { ...ready, tick: 0 },
    { ...ready, schemaOk: false },
  ]) {
    const errors: string[] = [];
    await assert.rejects(
      waitForStillsReadiness(readinessPage(viewer, timeout), {
        warn: assert.fail,
        error: (message) => errors.push(message),
      }),
      (error) => error === timeout,
    );
    assert.equal(errors.length, 1);
    assert.match(errors[0], /stills readiness timeout/);
  }
});

test("stills startup propagates other browser errors", async () => {
  const closed = new Error("Target page has been closed");
  await assert.rejects(
    waitForStillsReadiness(readinessPage(ready, closed), {
      warn: assert.fail,
      error: assert.fail,
    }),
    (error) => error === closed,
  );
});

test("the first frame can arrive after pack negotiation without relaxing the tick check", async () => {
  const view = { ...ready, tick: 0, framesReceived: 1 };
  const page = {
    async waitForFunction(
      fn: (requireReady: boolean) => unknown,
      arg: boolean,
      options: { timeout: number; polling: number },
    ) {
      const read = () =>
        runInNewContext(`(${fn.toString()})(arg)`, {
          window: { __viewer: view },
          arg,
        });
      assert.equal(read(), null);
      assert.equal(options.polling, 250);
      assert.ok(options.timeout >= 45_500 && options.timeout <= 90_000);
      view.tick = 1;
      view.framesReceived++;
      assert.equal(read()?.tick, 1);
    },
  } as unknown as Parameters<typeof waitForStillsReadiness>[0];
  await waitForStillsReadiness(page, { warn: assert.fail, error: assert.fail });
});

test("a replacement page retains the shorter readiness deadline", async () => {
  const page = {
    async waitForFunction(
      _fn: unknown,
      _arg: unknown,
      options: { timeout: number },
    ) {
      assert.equal(options.timeout, 30_000);
    },
  } as unknown as Parameters<typeof waitForStillsReadiness>[0];
  await waitForStillsReadiness(
    page,
    { warn: assert.fail, error: assert.fail },
    "recovery",
  );
});

const capture = {
  type: "capture" as const,
  id: "capture-1",
  minTick: 7,
  timeoutMs: 20_000,
  noSettle: true,
};

test("expired queued capture never invokes Playwright", async (t) => {
  t.mock.method(Date, "now", () => 21_000);
  const page = {
    waitForFunction: assert.fail,
    evaluate: assert.fail,
    screenshot: assert.fail,
  } as unknown as Parameters<typeof captureReadyFrame>[0];
  assert.equal(remainingCaptureMs(20_000), 0);
  await assert.rejects(
    captureReadyFrame(page, capture, 20_000, { warn: assert.fail }),
    /capture deadline exceeded during render readiness/,
  );
});

test("a queued capture spends only its remaining time and reserves the still and upload", async (t) => {
  let now = 15_000;
  t.mock.method(Date, "now", () => now);
  const waits: number[] = [];
  const warnings: string[] = [];
  let reads = 0;
  const page = {
    async waitForFunction(
      _fn: unknown,
      _arg: unknown,
      opts: { timeout: number },
    ) {
      waits.push(opts.timeout);
      if (waits.length === 1) {
        now += 1000;
        return;
      }
      now += opts.timeout;
      throw timeout;
    },
    async evaluate() {
      reads++;
      return reads === 1 ? undefined : 8;
    },
    async screenshot(opts: { timeout: number }) {
      assert.equal(opts.timeout, 2000);
      now += 1000;
      return Buffer.from("still");
    },
  } as unknown as Parameters<typeof captureReadyFrame>[0];
  const result = await captureReadyFrame(page, capture, 20_000, {
    warn: (message) => warnings.push(message),
  });
  assert.deepEqual(waits, [2000, 1000]);
  assert.equal(result.tick, 8);
  assert.equal(remainingCaptureMs(20_000), 2000);
  assert.equal(warnings.length, 1);
});

test("capture refuses a frame that regressed behind the requested tick", async (t) => {
  t.mock.method(Date, "now", () => 1000);
  let reads = 0;
  const page = {
    async waitForFunction() {},
    async evaluate() {
      reads++;
      return reads === 1 ? undefined : 6;
    },
    screenshot: assert.fail,
  } as unknown as Parameters<typeof captureReadyFrame>[0];
  await assert.rejects(
    captureReadyFrame(page, capture, 20_000, { warn: assert.fail }),
    /render tick 6 is older than requested 7/,
  );
});
