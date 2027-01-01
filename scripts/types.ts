export type Vec3 = [number, number, number];
export type Pos = { x: number; y: number; z: number };
export type Rotation = { yaw: number; pitch: number };
export type Face = 0 | 1 | 2 | 3 | 4 | 5;
export type MovementInput = {
  forward: boolean;
  back: boolean;
  left: boolean;
  right: boolean;
  jump: boolean;
  sneak: boolean;
};

/**
 * Payloads returned by the observation instructions.
 *
 * These mirror the Go structs the bot marshals into a status message's `data`
 * field. They are hand-written rather than generated because they are a
 * contract between the two sides: changing one without the other is a bug, and
 * a compile error here is the cheapest place to notice.
 */

/** Result of the `getState` instruction. */
export interface BotState {
  name: string;
  xuid: string;
  runtimeId: number;
  position: Pos;
  rotation: Rotation;
  health: number;
  maxHealth: number;
  onGround: boolean;
  gameMode: string;
  dimension: string;
  heldSlot: number;
  /** True while the bot is sneaking. */
  sneaking?: boolean;
  /**
   * Unique id of the entity the bot is riding, or 0 when not riding.
   * Set from the server's `SetActorLink`.
   */
  vehicleUniqueId?: number;
  /** Client tick the state was read at; the same clock viewer frames carry. */
  tick?: number;
  /** The server's camera override. Missing from bots older than this field. */
  camera?: BotCamera;
}

/** The server's camera override as the client holds it. */
export interface BotCamera {
  /**
   * True while the server's camera shows the view, false once it was cleared or
   * when none was ever set.
   */
  active: boolean;
  /** Camera changes received on this connection, to tell a new one from an old one. */
  seq: number;
  /** Preset of the last move, e.g. `minecraft:free`. */
  preset?: string;
  /** Where the last move puts the camera. */
  position?: Pos;
}

/** One inventory slot, as the bot sees it. */
export interface BotItemStack {
  slot: number;
  /** Item identifier, e.g. `minecraft:stone` or `pack:custom_item`. */
  name: string;
  count: number;
  customName?: string;
}

/** Result of the `getInventory` instruction. */
export interface BotInventory {
  heldSlot: number;
  items: BotItemStack[];
  offhand?: BotItemStack;
  armour?: {
    helmet?: BotItemStack;
    chestplate?: BotItemStack;
    leggings?: BotItemStack;
    boots?: BotItemStack;
  };
}

/** Wire stack receipt for the single namespaced item requested by a trace. */
export interface InventoryReceiptStack {
  slot: number;
  hotbarSlot?: number;
  itemType: number;
  count: number;
}

/** One inbound inventory-related packet observed by the bot. */
export interface InventoryReceipt {
  sequence: number;
  kind:
    | "inventory_slot"
    | "inventory_content"
    | "mob_equipment"
    | "take_item_actor"
    | "item_stack_response";
  window?: "inventory" | "offhand" | "armour" | "ui" | "other";
  container?: "hotbar" | "inventory" | "combined" | "offhand" | "other";
  subject?: "self" | "other";
  handler: "completed" | "error" | "unhandled";
  matchingSlots?: number;
  stacks?: InventoryReceiptStack[];
  responses?: number;
  failures?: number;
  changedSlots?: number;
}

/** Result of the bounded, opt-in `getInventoryReceipts` instruction. */
export interface InventoryReceiptReport {
  item: string;
  totals: Record<string, number>;
  dropped: number;
  receipts: InventoryReceipt[];
}

/** A button on a menu or modal form. */
export interface FormButtonContent {
  text: string;
  image?: string;
}

/** One element of a custom form. */
export interface FormElementContent {
  type: string;
  text?: string;
  options?: string[];
  [key: string]: unknown;
}

/** Compact metadata for an open form, without its text or images. */
export interface FormReceipt {
  /** Monotonically increasing per bot session, independent of form IDs. */
  sequence: number;
  /** Byte length of the server's uncompressed form JSON. */
  bytes: number;
  /** Menu button count, two for modal forms, zero for custom forms. */
  buttonCount: number;
  /** Bot response write to next form packet read. Only present for timed transitions. */
  elapsedMs?: number;
}

/**
 * Result of the `getForm` and `waitForForm` instructions: the form the bot
 * currently has open, or `null` when it has none.
 */
export interface OpenForm {
  type: "menu" | "modal" | "custom";
  title: string;
  /** Menu/modal body as received by the bot, preserving translated rawtext JSON. */
  body?: string;
  /** Present for menu forms. */
  buttons?: FormButtonContent[];
  /** Present for modal forms. */
  button1?: FormButtonContent;
  /** Present for modal forms. */
  button2?: FormButtonContent;
  /** Present for custom forms. */
  content?: FormElementContent[];
}

/** Result of the `getBlock` instruction. */
export interface BlockAtPosition {
  name: string;
  properties: { [key: string]: unknown };
  /** Raw palette ID returned only for an unresolved client block. */
  networkRuntimeId?: number;
  /** Server's StartGame block-ID hash mode, for unresolved client blocks. */
  hashedRuntimeIds?: boolean;
  /** Count of unique hashed permutations derived from received custom definitions. */
  customStateCount?: number;
}

/** One entity the bot can see. */
export interface NearbyEntity {
  runtimeId: number;
  type: string;
  name?: string;
  position: Pos;
  distance: number;
}

/** Result of the `getNearbyEntities` instruction. */
export interface NearbyEntities {
  entities: NearbyEntity[];
}

/** A message the bot received. */
export interface ReceivedMessage {
  text: string;
  receivedAtMs: number;
}

/** Result of the `getMessages` instruction. */
export interface ReceivedMessages {
  messages: ReceivedMessage[];
}

/** Result of the `clickFormButton` instruction. */
export interface ClickedFormButton {
  index: number;
  text: string;
}

/** Result of the `screenshot` instruction. */
export interface ScreenshotResult {
  path: string;
  width: number;
  height: number;
  bytes: number;
  tick: number;
}

/** Parameters for the `viewerMark` instruction (on-wire `mark` fields). */
export interface ViewerMarkParams {
  phase: string;
  runId?: string;
  suite?: string;
  test?: string;
  status?: string;
  message?: string;
  elapsedMs?: number;
  /**
   * Emitter wall clock (`Date.now()`). Capture harnesses prefer this over SSE
   * receipt time when stamping suite bounds for the timelapse cutter.
   */
  issuedAtMs?: number;
}

/**
 * Artefact attached to `[GOTESTBDS]` `testEnd` / `runEnd` payloads.
 * Shape matches what `bds-manager` parses.
 */
export interface TestArtifact {
  kind: "screenshot" | "video";
  path: string;
  bytes: number;
  width?: number;
  height?: number;
  tick?: number;
  durationMs?: number;
  label?: string;
  suite?: string;
  test?: string;
}

/** Result of the `pullArtifacts` instruction. */
export interface PullArtifactsResult {
  artifacts: TestArtifact[];
}
