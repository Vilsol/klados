const editors = new Map<Element, () => boolean>()

export function trackUnsavedEdits(el: Element, isDirty: () => boolean): () => void {
  editors.set(el, isDirty)
  return () => editors.delete(el)
}

export function hasUnsavedEdits(within: Element | null | undefined): boolean {
  if (!within) return false
  for (const [el, isDirty] of editors) {
    if (within.contains(el) && isDirty()) return true
  }
  return false
}

export function confirmDiscardEdits(within: Element | null | undefined): boolean {
  return !hasUnsavedEdits(within) || confirm('Discard unsaved YAML changes?')
}
