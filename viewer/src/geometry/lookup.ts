import type { AssetClient } from "../terrain/assetClient";

/** A pack may use the built-in namespace syntax when referring to a geometry. */
export function geometryIdentifierAliases(id: string): string[] {
  return [...new Set([id, id.replace(/^[^:]+:/, "")])];
}

/** Geometry IDs in a modern merged model file or a legacy keyed model file. */
function geometryIdentifiers(json: unknown): string[] {
  if (!json || typeof json !== "object") return [];
  const obj = json as Record<string, unknown>;
  const ids: string[] = [];
  if (Array.isArray(obj["minecraft:geometry"])) {
    for (const entry of obj["minecraft:geometry"]) {
      if (!entry || typeof entry !== "object") continue;
      const desc = (entry as Record<string, unknown>).description;
      if (!desc || typeof desc !== "object") continue;
      const id = (desc as Record<string, unknown>).identifier;
      if (typeof id === "string") ids.push(id);
    }
  }
  for (const key of Object.keys(obj)) {
    if (key.startsWith("geometry.")) ids.push(key);
  }
  return ids;
}

/**
 * Shared identifier index for the entity and terrain renderers. The build is
 * single-flight and publishes only after every model file has been inspected.
 * Combined model packs and legacy JSON files below models/ can contain IDs that have
 * no relationship to their filename.
 */
class GeometryLookup {
  private index: Promise<Map<string, string>> | null = null;

  constructor(private readonly client: AssetClient) {}

  async resolve(
    id: string,
    candidates: readonly string[],
  ): Promise<unknown | null> {
    const aliases = geometryIdentifierAliases(id);
    for (const path of candidates) {
      try {
        const json = await this.client.fetchJson(path);
        if (
          json &&
          geometryIdentifiers(json).some((found) => aliases.includes(found))
        )
          return json;
      } catch (error) {
        console.warn(
          `[geometry] cannot read candidate ${path}: ${String(error)}`,
        );
      }
    }

    if (!this.index) this.index = this.buildIndex();
    const index = await this.index;
    for (const alias of aliases) {
      const path = index.get(alias);
      if (path) return this.client.fetchJson(path);
    }
    return null;
  }

  private async buildIndex(): Promise<Map<string, string>> {
    const packIndex = await this.client.getIndex();
    const paths = Object.keys(packIndex)
      .filter(
        (path) =>
          path.endsWith(".geo.json") ||
          (path.startsWith("models/") && path.endsWith(".json")),
      )
      .sort();
    const locations: string[][] = new Array(paths.length);
    let next = 0;
    // Limit concurrent JSON reads even for packs with thousands of model files.
    const workers = Array.from(
      { length: Math.min(paths.length, 16) },
      async () => {
        for (;;) {
          const i = next++;
          if (i >= paths.length) return;
          const path = paths[i]!;
          try {
            locations[i] = geometryIdentifiers(
              await this.client.fetchJson(path),
            );
          } catch (error) {
            console.warn(`[geometry] cannot index ${path}: ${String(error)}`);
            locations[i] = [];
          }
        }
      },
    );
    await Promise.all(workers);

    const index = new Map<string, string>();
    for (const [i, ids] of locations.entries()) {
      for (const id of ids) {
        if (!index.has(id)) index.set(id, paths[i]!);
      }
    }
    return index;
  }
}

const lookups = new WeakMap<AssetClient, GeometryLookup>();

/** Entity and terrain consumers use one async model index per asset stack. */
export function geometryLookupFor(client: AssetClient): GeometryLookup {
  let lookup = lookups.get(client);
  if (!lookup) {
    lookup = new GeometryLookup(client);
    lookups.set(client, lookup);
  }
  return lookup;
}

/** Invalidate model paths alongside the pack byte/JSON cache on reload. */
export function clearGeometryLookup(client: AssetClient): void {
  lookups.delete(client);
}
