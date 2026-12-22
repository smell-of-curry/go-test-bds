import assert from "node:assert/strict";
import { test } from "node:test";

import { RemeshQueue } from "./remeshQueue";

test("bulk backfill prioritizes the supporting floor, feet and camera over distant sections", () => {
  const queue = new RemeshQueue();
  // A negative horizontal coordinate and feet exactly at a section boundary.
  queue.setFocus([-0.1, 80, -0.1], [64, 40, 0]);
  for (const key of [
    "8,8,8",
    "7,7,7",
    "-1,-1,6",
    "-2,-1,5",
    "4,0,2",
    "-1,-1,5",
    "-1,-1,4",
    "-1,0,4",
  ])
    queue.enqueue(key);

  queue.prioritize();
  assert.deepEqual(
    [queue.take(), queue.take(), queue.take()],
    ["-1,-1,4", "-1,-1,5", "4,0,2"],
  );
  assert.equal(queue.size, 5);
  // A background section gets its turn after four near sections, even while
  // other near sections remain queued.
  assert.ok(queue.take()?.startsWith("-"));
  assert.equal(queue.take(), "7,7,7");
  const rest: string[] = [];
  while (queue.size) rest.push(queue.take()!);
  assert.equal(new Set(rest).size, 3);
  assert.ok(rest.includes("8,8,8"));
});

test("moving focus promotes already queued local terrain without sorting the whole backlog", () => {
  const queue = new RemeshQueue();
  queue.setFocus([0.5, 64, 0.5]);
  queue.enqueue("10,0,4");
  queue.enqueue("5,0,4");
  queue.enqueue("5,0,3");
  queue.enqueue("12,0,4");

  queue.setFocus([80.5, 64, 0.5]);
  queue.enqueue("5,0,3"); // Already promoted; no duplicate work.
  assert.equal(queue.size, 4);
  assert.equal(queue.take(), "5,0,3");
  assert.equal(queue.take(), "5,0,4");
  assert.equal(queue.take(), "10,0,4");
  assert.equal(queue.take(), "12,0,4");
});

test("repeated local updates cannot starve the background queue", () => {
  const queue = new RemeshQueue();
  queue.setFocus([0.5, 64, 0.5]);
  queue.enqueue("9,9,4");
  queue.enqueue("10,10,4");

  for (let burst = 0; burst < 2; burst++) {
    for (let i = 0; i < 4; i++) {
      queue.enqueue("0,0,3");
      assert.equal(queue.take(), "0,0,3");
    }
    queue.enqueue("0,0,3");
    assert.equal(queue.take(), burst === 0 ? "9,9,4" : "10,10,4");
  }
  queue.delete("0,0,3");
  assert.equal(queue.size, 0);
  assert.equal(queue.take(), undefined);
});
