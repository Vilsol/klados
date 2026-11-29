// copyText writes text to the clipboard from inside a user gesture. The copy
// command also works where the async Clipboard API is missing (plain-HTTP
// serve mode), but WebKitGTK does not fire it from a focused empty textarea
// such as xterm's, so the async API covers that case. Where neither works
// (WebKit over plain HTTP), the text is selected in a scratch textarea and
// copied from there.
export function copyText(text: string): Promise<void> {
  let copied = false
  const onCopy = (e: ClipboardEvent) => {
    e.clipboardData?.setData('text/plain', text)
    e.preventDefault()
    copied = !!e.clipboardData
  }
  document.addEventListener('copy', onCopy, { capture: true })
  try {
    document.execCommand('copy')
  } catch {
    // no copy command
  } finally {
    document.removeEventListener('copy', onCopy, { capture: true })
  }
  if (copied) return Promise.resolve()
  if (navigator.clipboard) return navigator.clipboard.writeText(text)
  return copyFromSelection(text) ? Promise.resolve() : Promise.reject(new Error('Clipboard is not available'))
}

function copyFromSelection(text: string): boolean {
  const previous = document.activeElement
  const scratch = document.createElement('textarea')
  scratch.value = text
  scratch.readOnly = true
  scratch.style.position = 'fixed'
  scratch.style.opacity = '0'
  document.body.appendChild(scratch)
  scratch.focus()
  scratch.select()
  try {
    return document.execCommand('copy')
  } catch {
    return false
  } finally {
    scratch.remove()
    if (previous instanceof HTMLElement) previous.focus()
  }
}
