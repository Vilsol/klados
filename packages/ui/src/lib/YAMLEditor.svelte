<script lang="ts">
  import { onMount, onDestroy } from 'svelte'
  import { Dialog } from 'bits-ui'
  import { EditorView, tooltips, hoverTooltip } from '@codemirror/view'
  import { EditorState, StateEffect, Compartment } from '@codemirror/state'
  import { linter } from '@codemirror/lint'
  import { yamlSchemaLinter, yamlSchemaHover } from 'codemirror-json-schema/yaml'
  import { stateExtensions, handleRefresh } from 'codemirror-json-schema'
  import { yamlSchemaCompletion } from 'codemirror-yaml-completion'
  import { yaml as yamlLang } from '@codemirror/lang-yaml'
  import { parseYaml, parseYamlDocument, toYaml } from './kube-yaml'
  import DiffView from './DiffView.svelte'
  import { rainbowIndent, rainbowIndentTheme } from './cm-rainbow-indent'
  import { cmEditorTheme, cmYamlExtensions } from './cm-yaml-setup'
  import { trackUnsavedEdits } from './unsavedEdits'
  import { copyText } from './clipboard'

  let {
    obj,
    onupdate,
    ctxName,
    gvr,
    namespace,
    name,
    kind = '',
    onSave,
    onGetResource,
    isConflict = () => false,
    onGetSchema,
    onNotify,
    onSetEditorMode,
    onOpenUrl,
    onExport,
    saveDisabledReason = '',
  }: {
    obj: Record<string, any>
    onupdate?: (updated: Record<string, any>) => void
    ctxName: string
    gvr: string
    namespace: string
    name: string
    kind?: string
    /** base is the object the edited text derives from, so the host can refuse one it must not write back. */
    onSave?: (ctx: string, gvr: string, ns: string, parsed: Record<string, any>, base: Record<string, any>) => Promise<Record<string, any> | null>
    onGetResource?: (ctx: string, gvr: string, ns: string, name: string) => Promise<Record<string, any> | null>
    /** True for a save that lost to a newer version of the object (a 409); it starts the conflict flow instead of a toast. */
    isConflict?: (e: unknown) => boolean
    onGetSchema?: (ctx: string, gvr: string, kind: string) => Promise<Record<string, any>>
    onNotify?: (msg: string, type: 'info' | 'success' | 'error') => void
    onSetEditorMode?: (mode: string) => void
    onOpenUrl?: (url: string) => void
    onExport?: (filename: string, text: string) => void
    /** Why the host refuses a save now; editing stays open, Save is disabled. */
    saveDisabledReason?: string
  } = $props()

  let container: HTMLDivElement
  let view = $state.raw<EditorView | undefined>(undefined)
  let editing = $state(false)
  let saving = $state(false)
  let diffOpen = $state(false)
  let diffMode = $state<'split' | 'unified'>('split')
  let originalYaml = $state.raw('')
  let showIndentGuides = $state(true)
  let lineWrapping = $state(false)
  const rainbowCompartment = new Compartment()
  const wrapCompartment = new Compartment()
  let conflictError = $state<string | null>(null)
  let schemaLoaded = $state(false)
  let schema: Record<string, any> | null = null
  let hideManagedFields = $state(true)
  let editBase = ''
  // The object the edited text derives from: current moves on while editing,
  // the text does not until Refresh rebases it.
  let editFrom: Record<string, any> = {}

  // Follows obj, but also takes the server's answer to a save or refresh so
  // hosts that never pass a fresh obj back still edit the latest version.
  let current = $derived(obj)

  function makeYaml(o: Record<string, any>): string {
    const stripped = JSON.parse(JSON.stringify(o))
    if (hideManagedFields && stripped.metadata?.managedFields) delete stripped.metadata.managedFields
    return toYaml(stripped)
  }

  // yamlContent tracks both obj (live updates) and hideManagedFields (toggle)
  const yamlContent = $derived(makeYaml(current))

  /** Only what differs, so that the scroll place and a selection elsewhere stay. */
  function changed(from: string, to: string) {
    let head = 0
    while (head < from.length && head < to.length && from[head] === to[head]) head++
    let tail = 0
    while (tail < Math.min(from.length, to.length) - head && from[from.length - 1 - tail] === to[to.length - 1 - tail]) tail++
    return { from: head, to: from.length - tail, insert: to.slice(head, to.length - tail) }
  }

  // Sync editor document whenever yamlContent changes.
  // yamlContent is read unconditionally so it's always tracked — the dispatch
  // only fires after onMount has set view.
  $effect(() => {
    const content = yamlContent
    if (!editing && view) view.dispatch({ changes: changed(view.state.doc.toString(), content) })
  })

  $effect(() => {
    const exts = showIndentGuides ? [rainbowIndentTheme, rainbowIndent] : []
    view?.dispatch({ effects: rainbowCompartment.reconfigure(exts) })
  })

  $effect(() => {
    const ext = lineWrapping ? [EditorView.lineWrapping] : []
    view?.dispatch({ effects: wrapCompartment.reconfigure(ext) })
  })


  function baseExtensions(withSchema: Record<string, any> | null) {
    return [
      ...cmYamlExtensions({
        lang: withSchema ? safeSchemaExtensions(withSchema) : undefined,
        lineWrapping: false,
        rainbowIndent: false,
      }),
      wrapCompartment.of(lineWrapping ? [EditorView.lineWrapping] : []),
      rainbowCompartment.of([rainbowIndentTheme, rainbowIndent]),
    ]
  }

  function safeSchemaExtensions(s: Record<string, any>) {
    try {
      return [
        yamlLang(),
        linter(yamlSchemaLinter(), { needsRefresh: handleRefresh }),
        hoverTooltip(yamlSchemaHover()),
        stateExtensions(s as any),
        yamlSchemaCompletion(s as any),
      ]
    } catch {
      return yamlLang()
    }
  }

  // Where the user is: the caret if it is in view, or else the first line in view.
  function caret(of: EditorView, length: number): number {
    const { scrollTop, clientHeight } = of.scrollDOM
    const top = of.lineBlockAtHeight(scrollTop).from
    const { head } = of.state.selection.main
    const seen = head >= top && head <= of.lineBlockAtHeight(scrollTop + clientHeight).to
    return Math.min(seen ? head : top, length)
  }

  function initEditor(content: string, readonly: boolean) {
    const extensions = [
      ...baseExtensions(schema ?? null),
      EditorView.editable.of(!readonly),
      EditorState.readOnly.of(readonly),
      EditorView.contentAttributes.of({
        'aria-label': `YAML of ${name}`,
        ...(readonly ? { tabindex: '0', 'aria-readonly': 'true' } : { 'aria-description': 'Escape, then Tab, leaves the editor' }),
      }),
    ]
    // Create new editor before destroying old one so a failed init leaves content intact
    try {
      const newView = new EditorView({
        state: EditorState.create({ doc: content, extensions, selection: view && { anchor: caret(view, content.length) } }),
        parent: container,
        scrollTo: view?.scrollSnapshot(),
      })
      view?.destroy()
      view = newView
    } catch (e) {
      console.error('YAMLEditor init failed:', e)
    }
  }

  function handleDocClick(e: MouseEvent) {
    const a = (e.target as Element).closest('a')
    if (!a || !(a.closest('.cm-tooltip') || container.contains(a))) return
    if (a.protocol === 'http:' || a.protocol === 'https:') {
      e.preventDefault()
      onOpenUrl?.(a.href)
    }
  }

  onMount(async () => {
    container.addEventListener('focusin', () => onSetEditorMode?.('editor'))
    container.addEventListener('focusout', (e) => {
      if (!container.contains(e.relatedTarget as Node)) onSetEditorMode?.('normal')
    })

    initEditor(makeYaml(current), true)

    // Load schema in background and append extensions to the live editor without rebuilding
    if (ctxName && gvr && kind) {
      try {
        const s = await onGetSchema?.(ctxName, gvr, kind)
        if (s && Object.keys(s).length > 0 && view) {
          schema = s
          const exts = safeSchemaExtensions(s)
          if (!Array.isArray(exts) || exts.length > 0) {
            try {
              view.dispatch({ effects: StateEffect.appendConfig.of(exts) })
              schemaLoaded = true
            } catch {
              // Schema extensions incompatible — editor still works
            }
          }
        }
      } catch {
        // Schema is optional
      }
    }
  })

  let untrackEdits: (() => void) | undefined
  onMount(() => {
    document.addEventListener('click', handleDocClick)
    untrackEdits = trackUnsavedEdits(container, () => editing && !!view && view.state.doc.toString() !== editBase)
  })
  onDestroy(() => { view?.destroy(); document.removeEventListener('click', handleDocClick); untrackEdits?.() })

  function startEdit() {
    conflictError = null
    editing = true
    editFrom = current
    editBase = makeYaml(current)
    initEditor(editBase, false)
    view?.focus()
  }

  function cancelEdit() {
    editing = false
    conflictError = null
    initEditor(makeYaml(current), true)
  }

  async function save() {
    if (!view || saveDisabledReason) return
    saving = true
    conflictError = null
    try {
      const yamlText = view.state.doc.toString()
      const parsed = parseYaml(yamlText) as Record<string, any>
      const result = await onSave?.(ctxName, gvr, namespace, parsed, editFrom)
      if (result) {
        current = result
        onupdate?.(result)
        editing = false
        initEditor(makeYaml(result), true)
        onNotify?.('Changes applied.', 'success')
      }
    } catch (e: any) {
      if (isConflict(e)) {
        await handleConflict()
      } else {
        onNotify?.(e?.message ?? String(e), 'error')
      }
    } finally {
      saving = false
    }
  }

  // metadata changes on every write (resourceVersion, managedFields); only
  // the rest of it says what someone else changed.
  function comparable(k: string, v: any) {
    if (k !== 'metadata' || !v) return JSON.stringify(v)
    const { resourceVersion, managedFields, generation, ...rest } = v
    return JSON.stringify(rest)
  }

  async function handleConflict() {
    conflictError = 'Conflict: resource was modified on the server.'
    try {
      const latest = await onGetResource?.(ctxName, gvr, namespace, name)
      if (latest) {
        const changed = [...new Set([...Object.keys(editFrom), ...Object.keys(latest)])].filter(
          (k) => comparable(k, editFrom[k]) !== comparable(k, latest[k])
        )
        const serverRV = latest.metadata?.resourceVersion ?? '?'
        const ourRV = editFrom.metadata?.resourceVersion ?? '?'
        conflictError = `Conflict: resourceVersion ${ourRV} → ${serverRV}.`
        if (changed.length > 0) conflictError += ` Changed: ${changed.join(', ')}.`
        // Cancel then shows the object as it is now.
        current = latest
        onupdate?.(latest)
      }
    } catch {
      // The generic message stands.
    }
  }

  // Keeps the user's text: only its resourceVersion (and uid, of an object
  // that was made anew) moves to the latest object's, and the diff against the latest object is shown for review.
  async function refresh() {
    const latest = await onGetResource?.(ctxName, gvr, namespace, name).catch((e: unknown) => {
      onNotify?.(e instanceof Error ? e.message : String(e), 'error')
      return null
    })
    if (!latest || !view) return
    conflictError = null
    current = latest
    editFrom = latest
    onupdate?.(latest)
    const doc = parseYamlDocument(view.state.doc.toString())
    if (doc.errors.length === 0) {
      doc.setIn(['metadata', 'resourceVersion'], latest.metadata?.resourceVersion)
      if (doc.getIn(['metadata', 'uid'])) doc.setIn(['metadata', 'uid'], latest.metadata?.uid)
      view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: doc.toString({ indent: 2, indentSeq: true }) } })
    }
    openDiff()
  }

  function formatYaml() {
    if (!view) return
    try {
      const formatted = toYaml(parseYaml(view.state.doc.toString()))
      view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: formatted } })
    } catch {
      onNotify?.('Invalid YAML — cannot format', 'error')
    }
  }

  function openDiff() {
    originalYaml = makeYaml(current)
    diffOpen = true
  }


  function copyYaml() {
    copyText(makeYaml(current)).then(() => {
      onNotify?.('Copied YAML to clipboard', 'success')
    })
  }
</script>

<div class="flex flex-col h-full">
  <div class="flex items-center gap-2 px-3 py-1.5 border-b border-border bg-surface shrink-0 flex-wrap">
    {#if !editing}
      <button
        onclick={startEdit}
        disabled={!!saveDisabledReason}
        title={saveDisabledReason || undefined}
        class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
      >Edit</button>
    {:else}
      <button
        onclick={save}
        disabled={saving || !!saveDisabledReason}
        title={saveDisabledReason || undefined}
        class="text-xs px-2.5 py-1 rounded bg-accent text-accent-fg hover:opacity-90 transition-opacity disabled:opacity-50"
      >{saving ? 'Saving…' : 'Save'}</button>
      <button
        onclick={cancelEdit}
        class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors"
      >Cancel</button>
      <button
        onclick={formatYaml}
        class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors"
      >Format</button>
      <button
        onclick={openDiff}
        class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors"
      >Review Changes</button>
    {/if}

    {#if saveDisabledReason}
      <span class="text-xs text-destructive flex-1 min-w-0 truncate" data-yaml-save-blocked>{saveDisabledReason}</span>
    {/if}

    {#if conflictError}
      <span class="text-xs text-destructive flex-1 min-w-0 truncate">{conflictError}</span>
      <button
        onclick={refresh}
        class="text-xs px-2.5 py-1 rounded border border-destructive text-destructive hover:bg-destructive/10 transition-colors shrink-0"
      >Refresh</button>
    {/if}

    <label class="flex items-center gap-1.5 text-xs text-muted cursor-pointer select-none shrink-0 ml-auto">
      <input type="checkbox" bind:checked={hideManagedFields} class="accent-accent" />
      Hide managedFields
    </label>
    <label class="flex items-center gap-1.5 text-xs text-muted cursor-pointer select-none shrink-0">
      <input type="checkbox" bind:checked={showIndentGuides} class="accent-accent" />
      Indent guides
    </label>
    <label class="flex items-center gap-1.5 text-xs text-muted cursor-pointer select-none shrink-0">
      <input type="checkbox" bind:checked={lineWrapping} class="accent-accent" />
      Word wrap
    </label>

    {#if onExport}
      <button
        onclick={() => onExport(`${name}.yaml`, makeYaml(current))}
        class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors shrink-0"
      >Export</button>
    {/if}
    <button
      onclick={copyYaml}
      class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors shrink-0"
    >Copy</button>

    {#if schemaLoaded && !conflictError}
      <span class="text-xs text-muted">Schema active</span>
    {/if}
  </div>

  <div bind:this={container} inert={saving} class="flex-1 overflow-hidden" data-focus-mode="editor"></div>
</div>

<Dialog.Root bind:open={diffOpen}>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 bg-black/50 z-40" />
    <Dialog.Content class="fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 bg-surface border border-border rounded-lg shadow-xl p-4 w-auto max-w-[95vw]">
      <div class="flex items-center gap-2 mb-3">
        <span class="text-sm font-semibold flex-1">Review Changes</span>
        <button
          onclick={() => { diffMode = 'split' }}
          class="text-xs px-2.5 py-1 rounded border transition-colors {diffMode === 'split' ? 'bg-accent text-accent-fg border-accent' : 'border-border hover:bg-surface-hover'}"
        >Side by side</button>
        <button
          onclick={() => { diffMode = 'unified' }}
          class="text-xs px-2.5 py-1 rounded border transition-colors {diffMode === 'unified' ? 'bg-accent text-accent-fg border-accent' : 'border-border hover:bg-surface-hover'}"
        >Unified</button>
      </div>
      {#if diffOpen}
        <DiffView original={originalYaml} modified={view?.state.doc.toString() ?? ''} mode={diffMode} />
      {/if}
      <div class="flex items-center gap-2 mt-3 justify-end">
        <button
          onclick={() => { diffOpen = false }}
          class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors"
        >Back to Edit</button>
        <button
          onclick={async () => { await save(); diffOpen = false }}
          disabled={saving || !!saveDisabledReason}
          title={saveDisabledReason || undefined}
          class="text-xs px-2.5 py-1 rounded bg-accent text-accent-fg hover:opacity-90 transition-opacity disabled:opacity-50"
        >Apply</button>
      </div>
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
