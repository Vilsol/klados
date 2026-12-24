<script lang="ts">
  import { untrack } from 'svelte'
  import { MAX_LOG_LINES } from './logLimits'
  import { parseLogLine, putLines, type LogLine, type LogPlace } from './logLines'
  import VirtualLogViewer from './VirtualLogViewer.svelte'

  interface StreamingConfig { port: number; token: string; origin?: string }

  let { streamID, streamingConfig, showTimestamps = false, scrollToTopOnLoad = false, fontSize = 13, maxLines = MAX_LOG_LINES, onended }: {
    streamID: string
    streamingConfig: StreamingConfig
    showTimestamps?: boolean
    scrollToTopOnLoad?: boolean
    fontSize?: number
    maxLines?: number
    /** The stream is over: its end, or its socket was lost. */
    onended?: () => void
  } = $props()

  let lines: LogLine[] = $state.raw([])
  let droppedLines = $state(0)

  function put(place: LogPlace, more: string[]) {
    const after = putLines(lines, place, more.map(parseLogLine), maxLines)
    lines = after.lines
    droppedLines += after.dropped
  }
  let eofReached = $state(false)
  // The socket went away before the end of the log.
  let lost = $state(false)
  let eofHistory = $state(false)
  let lineBuffer = ''
  let viewer = $state<ReturnType<typeof VirtualLogViewer>>()

  export function visibleText(): string { return viewer?.visibleText() ?? '' }
  export function scrollToTop() { viewer?.scrollToTop() }

  $effect(() => {
    if (!initialLoading && scrollToTopOnLoad) {
      untrack(() => viewer?.scrollToTop())
    }
  })

  let ws: WebSocket | null = null
  let historyLoading = $state(false)
  let historyError = $state('')
  let lastHistoryLoad = 0
  let initialLoading = $state(true)
  let settleTimer: ReturnType<typeof setTimeout> | null = null

  function scheduleReady() {
    if (!initialLoading) return
    if (settleTimer) clearTimeout(settleTimer)
    settleTimer = setTimeout(() => {
      settleTimer = null
      initialLoading = false
    }, 150)
  }

  function setReady() {
    if (settleTimer) { clearTimeout(settleTimer); settleTimer = null }
    initialLoading = false
  }

  function buildURL(sid: string) {
    const origin = streamingConfig.origin ?? window.location.origin
    return `${origin.replace(/^http/, 'ws')}/ws/logs/${sid}`
  }

  function ingestChunk(chunk: string) {
    const parts = (lineBuffer + chunk).split('\n')
    lineBuffer = parts.pop() ?? ''
    if (parts.length > 0) put('end', parts)
    scheduleReady()
  }

  export function loadHistory() {
    const now = Date.now()
    if (historyLoading || eofHistory || !ws || ws.readyState !== WebSocket.OPEN) return
    if (droppedLines > 0 || lines.length >= maxLines) return
    if (now - lastHistoryLoad < 500) return
    lastHistoryLoad = now
    historyLoading = true
    historyError = ''
    ws.send(JSON.stringify({ type: 'load_history', count: 200 }))
  }

  $effect(() => {
    const sid = streamID
    if (!sid) return

    lines = []
    droppedLines = 0
    lineBuffer = ''
    eofReached = false
    lost = false
    eofHistory = false
    historyLoading = false
    historyError = ''
    lastHistoryLoad = 0
    initialLoading = true
    if (settleTimer) { clearTimeout(settleTimer); settleTimer = null }

    const socket = new WebSocket(buildURL(sid))
    socket.binaryType = 'arraybuffer'
    ws = socket
    // Log data arrives in binary frames that may end mid-character; text
    // frames are control messages only.
    const decoder = new TextDecoder()

    socket.onmessage = (e) => {
      if (typeof e.data !== 'string') {
        ingestChunk(decoder.decode(new Uint8Array(e.data), { stream: true }))
        return
      }
      let msg: { type?: string; message?: string; lines?: string[]; has_more?: boolean; error?: string }
      try {
        msg = JSON.parse(e.data)
      } catch {
        return
      }
      if (msg.type === 'eof') {
        const rest = decoder.decode()
        if (rest) ingestChunk(rest)
        // The last words of a program that died may lack their newline.
        if (lineBuffer) ingestChunk('\n')
        eofReached = true
        setReady()
        onended?.()
        return
      }
      if (msg.type === 'error') { put('end', [`[error: ${msg.message}]`]); setReady(); return }
      if (msg.type === 'history') {
        put('start', msg.lines ?? [])
        historyLoading = false
        historyError = msg.error ?? ''
        if (!msg.has_more) eofHistory = true
      }
    }
    // A container that has written nothing yet sends nothing.
    socket.onopen = () => scheduleReady()
    // Also of a connection that failed: a close follows every error.
    socket.onclose = () => {
      if (eofReached || ws !== socket) return
      lost = true
      put('end', ['[connection lost]'])
      setReady()
      onended?.()
    }

    return () => {
      ws = null
      socket.close()
      if (settleTimer) { clearTimeout(settleTimer); settleTimer = null }
    }
  })
</script>

{#if initialLoading}
  <div class="flex items-center justify-center h-full text-sm text-muted">Loading…</div>
{:else}
  <VirtualLogViewer
    bind:this={viewer}
    {lines}
    {eofReached}
    {lost}
    {eofHistory}
    {historyLoading}
    {historyError}
    {droppedLines}
    {maxLines}
    {showTimestamps}
    {fontSize}
    onLoadHistory={() => loadHistory()}
  />
{/if}
