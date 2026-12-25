import type {Tone} from "../model";

/** A tone, or "" for none: drawn in the default colour, which is not neutral's muted. */
export type ToneKey = Tone | "";

// info is the accent: the list's "running" badges have always been accent
// coloured, and ViewCell draws them through this table. ok and warn use the
// success and warning tokens (theme.css).
export const TONE_BADGE: Record<ToneKey, string> = {
  "": "bg-muted/10 text-fg border-border",
  neutral: "bg-muted/20 text-muted border-muted/30",
  ok: "bg-success/20 text-success border-success/30",
  warn: "bg-warning/20 text-warning border-warning/30",
  error: "bg-destructive/20 text-destructive border-destructive/30",
  info: "bg-accent/20 text-accent border-accent/30",
};

export const TONE_TEXT: Record<ToneKey, string> = {
  "": "",
  neutral: "text-muted",
  ok: "text-success",
  warn: "text-warning",
  error: "text-destructive",
  info: "text-accent",
};

/** Fills: bars, dots and squares. */
export const TONE_FILL: Record<ToneKey, string> = {
  "": "bg-accent",
  neutral: "bg-muted",
  ok: "bg-success",
  warn: "bg-warning",
  error: "bg-destructive",
  info: "bg-accent",
};

/** The dot of an object in a list, by how it is. */
export const HEALTH_DOT = {healthy: "bg-emerald-500", unhealthy: "bg-destructive", progressing: "bg-amber-500"} as const;
