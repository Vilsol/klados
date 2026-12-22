// The controls look like the app's own dialogs (@klados/ui Input, Combobox).
// Where a theme token is below 4.5:1 as text (destructive, and white on the
// accent and destructive fills) it is mixed darker or lighter; contrast.test.ts
// checks the result.

export const BOX = "bg-bg text-fg border rounded text-sm transition-colors";
export const EDGE = "border-border hover:border-accent";
export const EDGE_BAD = "border-destructive";
export const FOCUS = "focus-visible:outline-2 focus-visible:outline-offset-0 focus-visible:outline-accent focus:outline-none";
/** Disabled controls stay in the tab order, so that their reason can be read; aria-disabled marks them. */
export const DISABLED =
  "aria-disabled:bg-surface-hover/50 aria-disabled:text-muted aria-disabled:cursor-not-allowed aria-disabled:hover:border-border";
export const CONTROL = `${BOX} ${FOCUS} ${DISABLED} px-3 py-1.5 placeholder:text-muted`;
export const edge = (bad: boolean): string => (bad ? EDGE_BAD : EDGE);

export const ERROR_TEXT = "text-[color-mix(in_srgb,var(--color-destructive)_70%,var(--color-fg))]";
const BUTTON = `inline-flex items-center justify-center gap-1.5 px-3 py-1.5 text-sm rounded min-h-6 cursor-pointer transition-colors ${FOCUS} aria-disabled:cursor-not-allowed aria-disabled:opacity-50`;
export const BUTTONS = {
  default: `${BUTTON} border border-border text-fg hover:bg-surface-hover`,
  primary: `${BUTTON} bg-[color-mix(in_srgb,var(--color-accent)_80%,black)] text-accent-fg hover:opacity-90`,
  danger: `${BUTTON} bg-[color-mix(in_srgb,var(--color-destructive)_80%,black)] text-accent-fg hover:opacity-90`,
};
export const ICON_BUTTON = `inline-flex items-center justify-center shrink-0 min-w-6 min-h-6 rounded text-muted hover:text-fg hover:bg-surface-hover cursor-pointer ${FOCUS} aria-disabled:cursor-not-allowed aria-disabled:opacity-50`;

/** Masks text that no password control can hold. */
export const MASK = "[-webkit-text-security:disc]";
