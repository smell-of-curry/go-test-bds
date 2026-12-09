import assert from "node:assert/strict";
import { test } from "node:test";
import { runInNewContext } from "node:vm";

import { waitForStillsReadiness } from "./harness";

const ready = { schemaOk: true, tick: 7, framesReceived: 19, lastError: null };
const timeout = new Error("page.waitForFunction: Timeout 30000ms exceeded");
timeout.name = "TimeoutError";

function readinessPage(atDeadline: typeof ready | undefined, waitError?: Error) {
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
