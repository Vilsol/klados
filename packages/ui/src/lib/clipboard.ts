// copyText writes text to the clipboard from inside a user gesture. The copy
// command also works where the async Clipboard API is missing (plain-HTTP
// serve mode), but WebKitGTK does not fire it from a focused empty textarea
// such as xterm's, so the async API covers that case.
export function copyText(text: string) {
  let copied = false
  const onCopy = (e: ClipboardEvent) => {
    e.clipboardData?.setData('text/plain', text)
    e.preventDefault()
    copied = !!e.clipboardData
  }
  document.addEventListener('copy', onCopy, { capture: true })
  try {
    document.execCommand('copy')
  } finally {
    document.removeEventListener('copy', onCopy, { capture: true })
  }
  if (!copied) {
    void navigator.clipboard?.writeText(text)
  }
}
