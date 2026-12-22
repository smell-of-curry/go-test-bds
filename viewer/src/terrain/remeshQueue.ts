type Position = readonly [number, number, number];
type Section = { x: number; z: number; y: number };

/** Serve background sections even while nearby updates keep arriving. */
const NEAR_BURST = 4;

function sectionAt(pos: Position, below = false): Section {
  return {
    x: Math.floor(pos[0] / 16),
    z: Math.floor(pos[2] / 16),
    y: Math.floor((pos[1] - (below ? 1 : 0)) / 16),
  };
}

function sectionKey(section: Section): string {
  return `${section.x},${section.z},${section.y}`;
}

function sectionFromKey(key: string): Section {
  const [x, z, y] = key.split(",").map(Number);
  return { x: x!, z: z!, y: y! };
}

function sameSection(a: Section, b: Section): boolean {
  return a.x === b.x && a.z === b.z && a.y === b.y;
}

/**
 * A deduplicated remeshing queue. Bulk refreshes sort once around the actor's
 * feet, supporting floor and optional explicit camera. Ordinary dirty sections
 * retain insertion order within their lane; only a small neighbourhood is
 * promoted on section-boundary changes rather than sorting the backlog per
 * frame. Background work always receives a turn.
 */
export class RemeshQueue {
  private readonly near = new Set<string>();
  private readonly background = new Set<string>();
  private focus: Section[] = [];
  private nearStreak = 0;

  get size(): number {
    return this.near.size + this.background.size;
  }

  clear(): void {
    this.near.clear();
    this.background.clear();
    this.nearStreak = 0;
  }

  /**
   * Update priority when entering a new actor/camera section.
   * @param actor Feet position.
   * @param camera Explicit camera override, when supplied by the server.
   */
  setFocus(actor?: Position, camera?: Position): void {
    const next: Section[] = [];
    const add = (section: Section): void => {
      if (!next.some((existing) => sameSection(existing, section)))
        next.push(section);
    };
    if (actor?.every(Number.isFinite)) {
      // Exact block boundaries can put the supporting floor in the section
      // below the one containing the actor's feet. Draw that section first.
      add(sectionAt(actor, true));
      add(sectionAt(actor));
    }
    if (camera?.every(Number.isFinite)) add(sectionAt(camera));
    if (
      next.length === this.focus.length &&
      next.every((section, index) => sameSection(section, this.focus[index]!))
    )
      return;
    this.focus = next;

    // Promote only the bounded new neighbourhood. An existing near queue is
    // finite and continues in order, with background turns between bursts.
    const local = new Set<string>();
    for (const center of this.focus) {
      for (let dx = -1; dx <= 1; dx++) {
        for (let dz = -1; dz <= 1; dz++) {
          for (let dy = -1; dy <= 1; dy++) {
            const key = sectionKey({
              x: center.x + dx,
              z: center.z + dz,
              y: center.y + dy,
            });
            if (this.background.has(key)) local.add(key);
          }
        }
      }
    }
    for (const { key } of this.ordered(local)) {
      this.background.delete(key);
      this.near.add(key);
    }
  }

  /** Reorder a whole keyframe or mesher replacement once, before draining it. */
  prioritize(): void {
    if (!this.focus.length || !this.size) return;
    const ordered = this.ordered([...this.near, ...this.background]);
    this.near.clear();
    this.background.clear();
    this.nearStreak = 0;
    for (const { key, near } of ordered) {
      (near ? this.near : this.background).add(key);
    }
  }

  enqueue(key: string): void {
    if (this.near.has(key) || this.background.has(key)) return;
    const section = sectionFromKey(key);
    (this.isNear(section) ? this.near : this.background).add(key);
  }

  delete(key: string): void {
    this.near.delete(key);
    this.background.delete(key);
  }

  take(): string | undefined {
    const takeNear =
      this.near.size > 0 &&
      (this.nearStreak < NEAR_BURST || this.background.size === 0);
    const lane = takeNear ? this.near : this.background;
    const key = lane.values().next().value;
    if (key === undefined) return undefined;
    lane.delete(key);
    this.nearStreak = takeNear ? this.nearStreak + 1 : 0;
    return key;
  }

  private isNear(section: Section): boolean {
    return this.focus.some(
      (center) =>
        Math.max(
          Math.abs(section.x - center.x),
          Math.abs(section.z - center.z),
          Math.abs(section.y - center.y),
        ) <= 1,
    );
  }

  private score(section: Section): number {
    // Exact supporting floor, feet, and explicit camera sections outrank
    // their neighbours in that order. Remaining sections sort by distance.
    const exact = this.focus.findIndex((center) =>
      sameSection(center, section),
    );
    if (exact >= 0) return exact;
    return (
      this.focus.length +
      Math.min(
        ...this.focus.map(
          (center) =>
            (section.x - center.x) ** 2 +
            (section.z - center.z) ** 2 +
            (section.y - center.y) ** 2,
        ),
      )
    );
  }

  private ordered(keys: Iterable<string>) {
    return Array.from(keys, (key) => {
      const section = sectionFromKey(key);
      return { key, near: this.isNear(section), score: this.score(section) };
    }).sort((a, b) => a.score - b.score);
  }
}
