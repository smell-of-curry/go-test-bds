/** Maximum distinct missing asset path counters retained per capture run. */
const MAX_MISSING_PATHS = 64;

type MissingKind = "asset" | "layer";

/** Keep diagnostics limited to ordinary pack-relative content paths. */
function safePackPath(raw: string[]): string | null {
  if (!raw.length) return null;
  try {
    const segments = raw.map((segment) => decodeURIComponent(segment));
    if (
      segments.some(
        (segment) =>
          !segment ||
          segment === "." ||
          segment === ".." ||
          !/^[a-zA-Z0-9_.-]+$/.test(segment) ||
          segment.length > 96 ||
          // Never print UUIDs, hashes, or opaque token-like path segments.
          /[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}/i.test(
            segment,
          ) ||
          /[a-fA-F0-9]{16,}/.test(segment) ||
          /[0-9]{8,}/.test(segment) ||
          /[a-zA-Z0-9_-]{32,}/.test(segment) ||
          /^eyJ[a-zA-Z0-9_-]+\./.test(segment),
      )
    )
      return null;
    const path = segments.join("/").toLowerCase();
    if (/(^|\/)(players?|avatars?|user|users|skins)(\/|$)/.test(path))
      return null;
    // The viewer serves normal pack content under these directories; unknown
    // or opaque routes are counted without logging their text.
    if (
      path !== "blocks.json" &&
      path !== "manifest.json" &&
      !/^(textures|models|entity|animations|animation_controllers|render_controllers|materials|ui|texts|font|sound|sounds|particles|items|attachables)\//.test(
        path,
      )
    )
      return null;
    return path.length <= 256 ? path : null;
  } catch {
    return null;
  }
}

/** Aggregated, URL-free diagnostics for the viewer's own 404 responses. */
export class MissingAssetResponses {
  private readonly origin: string | null;
  private readonly paths = new Map<
    string,
    { kind: MissingKind; path: string; count: number }
  >();
  private asset404s = 0;
  private otherOwn404s = 0;
  private untrackedAsset404s = 0;

  constructor(
    url: string,
    private readonly maxPaths = MAX_MISSING_PATHS,
  ) {
    try {
      this.origin = new URL(url).origin;
    } catch {
      this.origin = null;
    }
  }

  /**
   * Record only a 404 at the viewer origin, using its pack-relative path.
   * The layer identifier and query/fragment are discarded before processing.
   */
  record(url: string, status: number): void {
    if (status !== 404 || !this.origin) return;
    let parsed: URL;
    try {
      parsed = new URL(url);
    } catch {
      return;
    }
    if (parsed.origin !== this.origin) return;
    const segments = parsed.pathname.split("/").slice(1);
    const prefix = segments[0];
    const kind =
      prefix === "asset" ? "asset" : prefix === "pack" ? "layer" : null;
    if (!kind) {
      this.otherOwn404s++;
      return;
    }
    this.asset404s++;
    const path = safePackPath(segments.slice(kind === "layer" ? 2 : 1));
    if (!path) {
      this.untrackedAsset404s++;
      return;
    }
    const key = `${kind}:${path}`;
    const found = this.paths.get(key);
    if (found) found.count++;
    else if (this.paths.size < this.maxPaths)
      this.paths.set(key, { kind, path, count: 1 });
    else this.untrackedAsset404s++;
  }

  summary() {
    return {
      asset404s: this.asset404s,
      otherOwn404s: this.otherOwn404s,
      untrackedAsset404s: this.untrackedAsset404s,
      paths: [...this.paths.values()].sort(
        (a, b) => b.count - a.count || a.path.localeCompare(b.path),
      ),
    };
  }
}
