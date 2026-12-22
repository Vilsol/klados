// Marks a block of readable text: clicking it gives it focus, app shortcuts
// treat that focus as editor mode (data-focus-mode), and Ctrl/Cmd+A selects
// the block's text rather than the whole page.
// stop: Tab reaches the block, for one that scrolls.
export function textRegion(node: HTMLElement, stop = false) {
  if (!node.hasAttribute('tabindex')) node.tabIndex = stop ? 0 : -1
  node.dataset.focusMode = 'editor'

  const onKeydown = (e: KeyboardEvent) => {
    if (e.defaultPrevented || e.key.toLowerCase() !== 'a' || !(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey) return
    const target = e.target instanceof Element ? e.target : null
    if (target?.closest('input, textarea, select, [contenteditable="true"]')) return
    window.getSelection()?.selectAllChildren(node)
    e.preventDefault()
  }
  node.addEventListener('keydown', onKeydown)

  return {
    destroy() {
      node.removeEventListener('keydown', onKeydown)
    },
  }
}
