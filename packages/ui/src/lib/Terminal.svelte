<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import { Terminal } from '@xterm/xterm'
  import { FitAddon } from '@xterm/addon-fit'
  import { WebglAddon } from '@xterm/addon-webgl'
  import { ClipboardAddon } from '@xterm/addon-clipboard'
  import { copyText } from './clipboard'
  import { notificationStore } from './stores/notification.svelte'

  // A program in the shell may put a text into the clipboard, as vim and tmux
  // do, and the user is told. It may not read it: whatever was copied last, a
  // password say, would go to the container.
  const programClipboard = {
    readText: () => '',
    writeText: (selection: string, text: string) => {
      if (selection !== 'c' || !text) return
      navigator.clipboard?.writeText(text).then(() => {
        notificationStore.push('The program in the shell copied a text to the clipboard')
      }, () => {})
    },
  }

  /** What is pasted types no control characters: an escape could end the bracketed paste, and the rest would run. */
  const plain = (text: string) => text.replace(/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f-\x9f]/g, '')

  interface StreamingConfig { port: number; token: string; origin?: string }

  const HIGH_WATER = 512 * 1024
  const LOW_WATER = 128 * 1024

  let { sessionID, streamingConfig, onstart, ondisconnect, useWebGL, fontSize = 13, onclear, inputBlocked = false }: {
    sessionID: string
    streamingConfig: StreamingConfig
    /** The shell runs. Its name is "" unless klados looked for one, and could tell. */
    onstart?: (shell: string) => void
    ondisconnect?: (info: { code: number; reason: string; receivedData: boolean }) => void
    useWebGL?: boolean
    fontSize?: number
    onclear?: (fn: () => void) => void
    /** Keystrokes are dropped, not sent to the session. */
    inputBlocked?: boolean
  } = $props()

  let container: HTMLDivElement

  let readyFlag = $state(false)
  let termRef: Terminal | null = null
  let fitAddonRef: FitAddon | null = null
  let sendResizeRef: (() => void) | null = null

  $effect(() => {
    const size = fontSize
    if (!readyFlag) return
    const t = untrack(() => termRef)
    const fa = untrack(() => fitAddonRef)
    const notify = untrack(() => sendResizeRef)
    if (!t || !fa) return
    t.options.fontSize = size
    requestAnimationFrame(() => { fa.fit(); notify?.() })
  })

  let opened = $state(false)

  // Not before the terminal is open: where there is no WebGL the addon throws
  // then, and xterm would not open. Without it xterm draws by itself, as it
  // does again after the graphics driver took the context away.
  $effect(() => {
    const term = untrack(() => termRef)
    if (!useWebGL || !opened || !term) return
    let addon: WebglAddon
    try {
      addon = new WebglAddon()
      term.loadAddon(addon)
    } catch {
      return
    }
    addon.onContextLoss(() => addon.dispose())
    return () => addon.dispose()
  })

  function buildURL() {
    const origin = streamingConfig.origin ?? window.location.origin
    return `${origin.replace(/^http/, 'ws')}/ws/exec/${sessionID}`
  }

  onMount(() => {
    const term = new Terminal({
      scrollback: 10000,
      fontFamily: 'monospace',
      fontSize,
      cursorBlink: true,
    })

    const fitAddon = new FitAddon()
    term.loadAddon(fitAddon)

    // Ctrl+C is the shell's interrupt, so outside macOS copy is Ctrl+Shift+C
    // as in Linux terminals, and Ctrl+C while text is selected as in Windows
    // Terminal.
    // Ctrl+V stays the shell's quoted-insert; paste is Ctrl+Shift+V or
    // Shift+Insert. Those are left to the webview so its paste event reaches
    // xterm (which applies bracketed paste); when a webview does not paste on
    // them, the clipboard is read and pasted through xterm instead.
    // Tab is the shell's too. After Ctrl+Shift+M it moves the focus, so that
    // the keyboard can leave.
    let tabLeaves = false
    container.addEventListener('focusout', () => { tabLeaves = false })
    let pasted = false
    container.addEventListener('paste', (e) => {
      pasted = true
      const text = e.clipboardData?.getData('text/plain') ?? ''
      if (plain(text) === text) return
      e.preventDefault()
      e.stopPropagation()
      term.paste(plain(text))
    }, { capture: true })

    term.attachCustomKeyEventHandler((e) => {
      if (e.type === 'keydown' && e.ctrlKey && e.shiftKey && !e.altKey && !e.metaKey && e.key.toLowerCase() === 'm') {
        tabLeaves = !tabLeaves
        e.preventDefault()
        return false
      }
      if (tabLeaves && e.key === 'Tab') return false
      const isPaste = e.type === 'keydown' && !e.altKey && !e.metaKey && e.shiftKey &&
        ((e.ctrlKey && e.key.toLowerCase() === 'v') || (!e.ctrlKey && e.key === 'Insert'))
      if (isPaste) {
        pasted = false
        setTimeout(() => {
          if (pasted) return
          navigator.clipboard?.readText().then((text) => { if (text) term.paste(plain(text)) }, () => {})
        })
        return false
      }
      const isCopy = e.type === 'keydown' && e.ctrlKey && !e.altKey && !e.metaKey && e.key.toLowerCase() === 'c'
      if (!isCopy || (!e.shiftKey && !term.hasSelection())) return true
      if (term.hasSelection()) {
        copyText(term.getSelection()).catch(() => notificationStore.error('The selection could not be copied'))
        if (!e.shiftKey) term.clearSelection()
      }
      e.preventDefault()
      return false
    })


    try {
      term.loadAddon(new ClipboardAddon(undefined, programClipboard))
    } catch {
      // optional
    }

    termRef = term
    fitAddonRef = fitAddon
    onclear?.(() => term.clear())
    readyFlag = true

    const ws = new WebSocket(buildURL())
    ws.binaryType = 'arraybuffer'

    function sendResize() {
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }))
      }
    }

    sendResizeRef = sendResize
    ws.onopen = () => sendResize()

    // xterm queues output it has not parsed yet and throws it away past 50 MB,
    // so the server is asked to hold output while more than HIGH_WATER bytes
    // wait, until xterm is back under LOW_WATER.
    let unparsed = 0
    let paused = false
    function sendFlow(type: 'pause' | 'resume') {
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type }))
      }
    }

    let receivedData = false
    let started = false
    let failure = ''
    ws.onmessage = (e) => {
      if (typeof e.data === 'string') {
        const told = JSON.parse(e.data)
        if (told.type === 'shell') {
          started = true
          onstart?.(told.name)
        } else {
          failure = told.message
        }
        return
      }
      if (e.data instanceof ArrayBuffer) {
        if (!started) {
          started = true
          onstart?.('')
        }
        receivedData = true
        const chunk = new Uint8Array(e.data)
        unparsed += chunk.length
        term.write(chunk, () => {
          unparsed -= chunk.length
          if (paused && unparsed < LOW_WATER) {
            paused = false
            sendFlow('resume')
          }
        })
        if (!paused && unparsed > HIGH_WATER) {
          paused = true
          sendFlow('pause')
        }
      }
    }

    ws.onclose = (e) => {
      term.writeln('\r\n[session closed]')
      ondisconnect?.({ code: e.code, reason: failure || e.reason, receivedData })
    }

    ws.onerror = () => term.writeln('\r\n[connection error]')

    term.onData((data) => {
      if (ws.readyState === WebSocket.OPEN && !inputBlocked) {
        ws.send(new TextEncoder().encode(data))
      }
    })

    const ro = new ResizeObserver((entries) => {
      const { width, height } = entries[0].contentRect
      if (width === 0 || height === 0) return
      if (!term.element) {
        term.open(container)
        opened = true
      }
      fitAddon.fit()
      sendResize()
    })
    ro.observe(container)

    return () => {
      readyFlag = false
      termRef = null
      fitAddonRef = null
      sendResizeRef = null
      ro.disconnect()
      ws.close()
      term.dispose()
    }
  })
</script>

<div bind:this={container} class="h-full w-full bg-[#1a1a1a] overflow-hidden"></div>
