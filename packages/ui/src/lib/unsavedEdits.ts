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
}

interface Edits {
  el: Element
  isDirty: () => boolean
  typed?: () => Typed
  gone?: boolean
}

const editors = new Set<Edits>()
let kept: Typed[] = []

/** typed is what somebody typed there, for lostEdits. It is asked after the end of the editor, too. */
export function trackUnsavedEdits(el: Element, isDirty: () => boolean, typed?: () => Typed): () => void {
  const edits: Edits = { el, isDirty, typed }
  editors.add(edits)
  return () => {
    edits.gone = true
    setTimeout(() => editors.delete(edits))
  }
}

export function hasUnsavedEdits(within: Element | null | undefined): boolean {
  if (!within) return false
  for (const { el, isDirty, gone } of editors) {
    if (!gone && within.contains(el) && isDirty()) return true
  }
  return false
}

export function confirmDiscardEdits(within: Element | null | undefined): boolean {
  return !hasUnsavedEdits(within) || confirm('Discard unsaved YAML changes?')
}

/** What was typed and not saved in the editors that ended just now, with the part of the page that they were in. */
export function lostEdits(): Typed[] {
  const lost = [...editors].filter((e) => e.gone && e.typed)
  for (const e of lost) editors.delete(e)
  return lost.flatMap((e) => (e.isDirty() ? (e.typed?.() ?? []) : []))
}

/** Keeps them for the editors that are made anew. Returns what takes back those that no editor took. */
export function keepTyped(typed: Typed[]): () => Typed[] {
  kept.push(...typed)
  return () => {
    const left = kept.filter((t) => typed.includes(t))
    kept = kept.filter((t) => !left.includes(t))
    return left
  }
}

/** The text that was kept for this editor, once. */
export function takeTyped(of: string): Typed | undefined {
  const mine = kept.find((t) => t.of === of)
  kept = kept.filter((t) => t !== mine)
  return mine
}
