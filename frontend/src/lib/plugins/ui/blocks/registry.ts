import {getLogger} from "$lib/logger";
import type {Component} from "svelte";
import type {Action, Block, BlockActions, BlockCode} from "../model";

// The blocks drawn outside this folder: collections and actions (T23), host
// blocks (T24), forms (T28). Each folder registers its components once, from
// a module ui/index.ts imports:
//
//   registerBlocks({table: TableBlock, list: ListBlock});
//
// A component gets {block} and reads the rest with getPanel() and
// getPlacement(). Block.svelte has already drawn the states pending, error
// and unavailable, so it only sees blocks that carry their content.

type Own =
  | "text"
  | "markdown"
  | "callout"
  | "emptyState"
  | "fields"
  | "stats"
  | "diff"
  | "section"
  | "group"
  | "tabs"
  | "columns"
  | "grid"
  | "card"
  | "repeat"
  | "code";

type Others = {[K in Exclude<Block["t"], Own>]: Component<{block: Extract<Block, {t: K}>}>} & {
  /** A code block that names an object to read (code.source): the host's text, live. */
  codeSource: Component<{block: BlockCode}>;
};

const components = new Map<string, Component<{block: Block}>>();
const log = getLogger("plugin-ui");
const logged = new Set<string>();

export function registerBlocks(blocks: Partial<Others>): void {
  for (const [type, component] of Object.entries(blocks)) {
    components.set(type, component as unknown as Component<{block: Block}>);
  }
}

export function registeredBlock(type: string): Component<{block: Block}> | undefined {
  return components.get(type);
}

/** Logs once per type that this renderer cannot draw it. */
export function logUnknown(type: string): void {
  if (!logged.has(type)) {
    logged.add(type);
    log.warn(`this renderer has no "${type}" block`);
  }
}

export function logFailure(block: Block, error: unknown): void {
  log.error(`block ${block.k} (${block.t}) failed to draw`, error);
}

/** The actions of a callout, section, card or empty state, as the actions block that draws them. */
export function actionsBlock(k: string, actions: Action[] | undefined, align: "start" | "end" = "start"): BlockActions | undefined {
  return actions && actions.length > 0 ? {t: "actions", k: `${k}:actions`, actions, align} : undefined;
}
