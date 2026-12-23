import type {Action} from "../model";

const FOCUS = "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";
/** Off is a look of its own rather than an opacity: its label must stay readable. */
const OFF = "aria-disabled:cursor-not-allowed aria-disabled:bg-transparent aria-disabled:text-muted aria-disabled:border-dashed aria-disabled:border-border";
const BASE = `inline-flex items-center justify-center gap-1.5 min-w-0 max-w-full border rounded text-sm text-start cursor-pointer transition-colors ${FOCUS} ${OFF}`;

export const BUTTON: Record<NonNullable<Action["intent"]>, string> = {
  default: `${BASE} border-border bg-bg text-fg hover:bg-surface-hover`,
  primary: `${BASE} border-accent bg-accent text-accent-fg hover:bg-accent/90`,
  danger: `${BASE} border-destructive/60 text-destructive hover:bg-destructive/10`,
};
/** The button of a confirmation that destroys something. */
export const DANGER_FILLED = `${BASE} border-destructive bg-destructive text-bg hover:bg-destructive/90`;
export const NORMAL = "px-3 py-1.5";
export const SMALL = "px-2 py-0.5 min-h-6 text-xs";
export const ICON_ONLY = "min-w-6 min-h-6 px-1";

export const MENU = "plugin-ui bg-bg text-fg border border-border rounded shadow-lg py-1 z-50 min-w-36 max-w-80 max-h-[60vh] overflow-y-auto focus:outline-none";
export const MENU_ITEM = "flex items-start gap-2 px-3 py-1.5 text-sm cursor-pointer outline-none data-highlighted:bg-surface-hover aria-disabled:cursor-not-allowed aria-disabled:text-muted";
