import { createServer } from "node:http";
import { createConnection, type Socket } from "node:net";
import { once } from "node:events";
import { expect, test } from "@playwright/test";

import { closeFixtureHttpServer, createPushableStream } from "./fixtureServer";
import { startTerrainAssetServer } from "./terrainAssetServer";

test("fixture shutdown closes a reconnected stream and a half-open request", async () => {
  const stream = createPushableStream([{ type: "hello" }]);
  const server = createServer((req, res) => stream.handle(req, res));
  let socket: Socket | undefined;
  let first: Response | undefined;
  let reconnected: Response | undefined;
  try {
    await new Promise<void>((resolve) =>
      server.listen(0, "127.0.0.1", resolve),
    );
    const addr = server.address();
    if (!addr || typeof addr === "string")
      throw new Error("test listener did not bind");

    const url = `http://127.0.0.1:${addr.port}/stream`;
    first = await fetch(url);
    expect(stream.attached).toBe(1);
    // Reconnect-sensitive tests deliberately close the stream, not the server.
    stream.closeAll();
    await first.body?.cancel();
    reconnected = await fetch(url);
    expect(stream.attached).toBe(1);

    // An incomplete browser preconnection has no SSE response for closeAll()
    // to end, but still prevents a plain server.close() callback from running.
    const accepted = once(server, "connection");
    socket = createConnection({ port: addr.port, host: "127.0.0.1" });
    await Promise.all([accepted, once(socket, "connect")]);
    socket.write("GET /stream HTTP/1.1\r\nHost: localhost\r\n");
    const disconnected = new Promise<void>((resolve) => {
      socket!.once("close", () => resolve());
      // A forcibly closed server connection may report a TCP reset.
      socket!.on("error", () => undefined);
    });
    stream.closeAll();
    await closeFixtureHttpServer(server);
    await disconnected;
    expect(socket.destroyed).toBe(true);
    expect(server.listening).toBe(false);
  } finally {
    socket?.destroy();
    stream.closeAll();
    if (server.listening) await closeFixtureHttpServer(server);
    await first?.body?.cancel().catch(() => undefined);
    await reconnected?.body?.cancel().catch(() => undefined);
  }
});

test("terrain server releases a browser preconnection on shutdown", async () => {
  const assets = await startTerrainAssetServer();
  const socket = createConnection({
    port: Number(new URL(assets.url).port),
    host: "127.0.0.1",
  });
  try {
    await once(socket, "connect");
    socket.write("GET /asset/blocks.json HTTP/1.1\r\nHost: localhost\r\n");
    const closed = new Promise<void>((resolve) => {
      socket.once("close", () => resolve());
      socket.on("error", () => undefined);
    });
    const response = await fetch(assets.url + "/packs");
    await response.arrayBuffer();
    expect(response.ok).toBe(true);
    await assets.close();
    await closed;
    expect(socket.destroyed).toBe(true);
  } finally {
    socket.destroy();
  }
});
