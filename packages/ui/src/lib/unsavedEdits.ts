/** A text that somebody typed, of an editor that broke. */
export interface Typed {
  /** Which editor takes it back (takeTyped); without it none does. */
  of?: string
  /** What it is, for the user: "YAML of web-1". */
  name: string
  text: string
  /** What else the editor has to know of it. */
  state?: unknown
  /** An editor broke with it before. */
  again?: boolean
  /** It is not lost: what is drawn anew has it. */
  stays?: boolean
}

interface Edits {
  el: Element
  isDirty: () => boolean
  typed?: () => Typed
  gone?: boolean
}

const editors = new Set<Edits>()
let kept: Typed[] = []
/** What editors took just now: one that breaks while it is made has not said yet that it has it. */
const taken = new Set<Typed>()

/** typed is what somebody typed there, for lostEdits. It is asked after the end of the editor, too. */
export function trackUnsavedEdits(el: Element, isDirty: () => boolean, typed?: () => Typed): () => void {
  const edits: Edits = { el, isDirty, typed }
  editors.add(edits)
  return () => {
    edits.gone = true
    setTimeout(() => editors.delete(edits))
  }
}

/** For lostEdits: what was typed in something that ends just now, and about which nobody is asked. */
export function endedWith(typed: Typed): void {
  const edits: Edits = { el: document.body, isDirty: () => true, typed: () => typed, gone: true }
  editors.add(edits)
  setTimeout(() => editors.delete(edits))
}

export function hasUnsavedEdits(within: Element | null | undefined): boolean {
  if (!within) return false
  for (const { el, isDirty, gone } of editors) {
    if (!gone && within.contains(el) && isDirty()) return true
  }
  return false
}

export function confirmDiscardEdits(within: Element | null | undefined): boolean {
  return !hasUnsavedEdits(within) || confirm('Discard unsaved changes?')
}

/** What was typed and not saved in the editors that ended just now, with the part of the page that they were in. */
export function lostEdits(): Typed[] {
  const lost = [...editors].filter((e) => e.gone && e.typed)
  for (const e of lost) editors.delete(e)
  const typed = lost.flatMap((e) => (e.isDirty() ? (e.typed?.() ?? []) : []))
  for (const t of taken) if (typed.some((l) => l.of === t.of)) taken.delete(t)
  return typed
}

/** Keeps them for the editors that are made anew. Returns what takes back those that no editor took, or that broke with it at once. */
export function keepTyped(typed: Typed[]): () => Typed[] {
  kept.push(...typed)
  return () => {
    const left = kept.filter((t) => typed.includes(t))
    kept = kept.filter((t) => !left.includes(t))
    return [...left, ...typed.filter((t) => taken.has(t)).map((t) => ({ ...t, again: true }))]
  }
}

/** The text that was kept for this editor, once. */
export function takeTyped(of: string): Typed | undefined {
  const mine = kept.find((t) => t.of === of)
  kept = kept.filter((t) => t !== mine)
  if (mine) {
    taken.add(mine)
    setTimeout(() => taken.delete(mine))
  }
  return mine
}
