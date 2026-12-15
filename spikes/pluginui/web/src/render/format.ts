import {getContext, setContext} from "svelte";
import {formatAge} from "$lib/utils/age";
import type {Tone, VRef} from "./model";

// ok is green, not the app's accent: accent is blue and would read as info.
export const TONE_TEXT: Record<Tone, string> = {
  neutral: "text-muted",
  ok: "text-emerald-500",
  warn: "text-amber-500",
  error: "text-destructive",
  info: "text-sky-400",
};

// ViewCell's badge classes, keyed by tone instead of guessed from the text.
export const TONE_BADGE: Record<Tone | "", string> = {
  "": "bg-muted/10 text-fg border-border",
  neutral: "bg-muted/20 text-muted border-muted/30",
  ok: "bg-emerald-500/20 text-emerald-500 border-emerald-500/30",
  warn: "bg-amber-500/20 text-amber-500 border-amber-500/30",
  error: "bg-destructive/20 text-destructive border-destructive/30",
  info: "bg-sky-400/20 text-sky-400 border-sky-400/30",
};

export const TONE_BAR: Record<Tone | "", string> = {
  "": "bg-accent",
  neutral: "bg-muted",
  ok: "bg-emerald-500",
  warn: "bg-amber-500",
  error: "bg-destructive",
  info: "bg-sky-400",
};

/** formatAge for both directions: "5d" in the past, "in 30d" in the future (formatAge clamps those to "0s"). */
export function relAge(time: string, now: number): string {
  const t = Date.parse(time);
  if (Number.isNaN(t) || t <= now) {
    return formatAge(time, now);
  }
  return `in ${formatAge(new Date(now - (t - now)).toISOString(), now)}`;
}

export function refTarget(ref: VRef): string {
  const what = ref.gvr || [ref.group, ref.kind].filter(Boolean).join("/");
  const where = ref.namespace ? `${ref.namespace}/${ref.name}` : ref.name;
  return `${what} ${where}`;
}

const NOW = Symbol("pluginui-now");

/** The clock values are drawn against: the entry's `now`, so screenshots are reproducible. */
export function setNow(get: () => number) {
  setContext(NOW, get);
}

export function getNow(): () => number {
  return getContext<(() => number) | undefined>(NOW) ?? Date.now;
}
