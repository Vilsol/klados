import {
  EditorView,
  keymap,
  lineNumbers,
  highlightActiveLine,
  highlightActiveLineGutter,
  tooltips,
} from '@codemirror/view'
import { defaultKeymap, history, historyKeymap, indentMore, indentLess } from '@codemirror/commands'
import { yaml as yamlLang } from '@codemirror/lang-yaml'
import { searchKeymap, search } from '@codemirror/search'
import { defaultHighlightStyle, HighlightStyle, syntaxHighlighting, foldGutter, foldKeymap } from '@codemirror/language'
import { oneDarkHighlightStyle } from '@codemirror/theme-one-dark'
import { autocompletion, completionKeymap, completionStatus, closeBrackets, closeBracketsKeymap } from '@codemirror/autocomplete'
import { type Extension, Prec } from '@codemirror/state'
import { ViewPlugin } from '@codemirror/view'
import { rainbowIndent, rainbowIndentTheme } from './cm-rainbow-indent'

export const cmEditorTheme = EditorView.theme({
  '&': { height: '100%', fontSize: '12.5px', backgroundColor: 'var(--color-bg)', color: 'var(--color-fg)' },
  '.cm-content': { padding: '4px 0', fontFamily: '"JetBrains Mono", "Fira Code", ui-monospace, monospace', caretColor: 'var(--color-accent)' },
  '.cm-gutters': { backgroundColor: 'var(--color-surface)', color: 'var(--color-muted)', borderRight: '1px solid var(--color-border)', minWidth: '3rem' },
  '.cm-lineNumbers .cm-gutterElement': { padding: '0 8px', minWidth: '2.5rem' },
  '.cm-foldGutter .cm-gutterElement': { padding: '0 2px', cursor: 'pointer' },
  '.cm-activeLineGutter': { backgroundColor: 'var(--color-surface-hover)', color: 'var(--color-fg)' },
  '.cm-activeLine': { backgroundColor: 'color-mix(in srgb, var(--color-surface-hover) 40%, transparent)' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--color-accent)' },
  '.cm-selectionBackground': { backgroundColor: 'color-mix(in srgb, var(--color-accent) 20%, transparent)' },
  '&.cm-focused .cm-selectionBackground': { backgroundColor: 'color-mix(in srgb, var(--color-accent) 30%, transparent)' },
  '.cm-foldPlaceholder': { backgroundColor: 'var(--color-surface)', border: '1px solid var(--color-border)', color: 'var(--color-muted)', borderRadius: '3px', padding: '0 4px' },
  '.cm-scroller': { overflow: 'auto', lineHeight: '1.6' },
  '.cm-searchMatch': { backgroundColor: 'color-mix(in srgb, var(--color-accent) 25%, transparent)', outline: '1px solid color-mix(in srgb, var(--color-accent) 50%, transparent)' },
  '.cm-searchMatch.cm-searchMatch-selected': { backgroundColor: 'color-mix(in srgb, var(--color-accent) 50%, transparent)' },
  '.cm-panels': { backgroundColor: 'var(--color-surface)', borderTop: '1px solid var(--color-border)', color: 'var(--color-fg)' },
  '.cm-panel input': { backgroundColor: 'var(--color-bg)', border: '1px solid var(--color-border)', color: 'var(--color-fg)', borderRadius: '3px', padding: '1px 4px' },
  '.cm-panel button': { backgroundColor: 'var(--color-surface)', backgroundImage: 'none', border: '1px solid var(--color-border)', color: 'var(--color-fg)', borderRadius: '3px', cursor: 'pointer', padding: '1px 6px' },
  '.cm-panel button:hover': { backgroundColor: 'var(--color-surface-hover)' },
  '.cm-panel.cm-search label': { color: 'var(--color-fg)' },
  '.cm-panel.cm-search [name="close"]': { color: 'var(--color-fg)', backgroundColor: 'transparent', border: 'none' },
  '.cm-tooltip': { backgroundColor: 'var(--color-surface)', border: '1px solid var(--color-border)', color: 'var(--color-fg)', borderRadius: '4px', zIndex: '9999' },
  '.cm-tooltip-hover': { backgroundColor: 'var(--color-surface)', border: '1px solid var(--color-border)', color: 'var(--color-fg)', borderRadius: '4px', zIndex: '9999' },
  '.cm-tooltip .cm-tooltip-section:not(:first-child)': { borderTop: '1px solid var(--color-border)' },
  '.cm-tooltip.cm-tooltip-autocomplete': { backgroundColor: 'var(--color-surface)', border: '1px solid var(--color-border)', borderRadius: '4px', zIndex: '9999' },
  '.cm-tooltip-autocomplete ul li': { padding: '2px 8px' },
  '.cm-tooltip-autocomplete ul li[aria-selected]': { backgroundColor: 'color-mix(in srgb, var(--color-accent) 25%, transparent)', color: 'var(--color-fg)' },
  '.cm-completionLabel': { fontSize: '12.5px' },
  '.cm-completionDetail': { fontSize: '11px', color: 'var(--color-muted)', fontStyle: 'normal', marginLeft: '8px' },
})

// Its orange is 3.8:1 on white.
const lightHighlightStyle = HighlightStyle.define(defaultHighlightStyle.specs.map((s) => (s.color === '#e40' ? { ...s, color: '#b33000' } : s)))

function darkTheme(): boolean {
  const { classList } = document.documentElement
  return !classList.contains('light') && (classList.contains('dark') || window.matchMedia('(prefers-color-scheme: dark)').matches)
}

export function cmYamlExtensions(opts?: {
  lang?: Extension
  lineWrapping?: boolean
  rainbowIndent?: boolean
}): Extension[] {
  const exts: Extension[] = [
    lineNumbers(),
    highlightActiveLine(),
    highlightActiveLineGutter(),
    foldGutter(),
    history(),
    closeBrackets(),
    autocompletion(),
    syntaxHighlighting(darkTheme() ? oneDarkHighlightStyle : lightHighlightStyle),
    opts?.lang ?? yamlLang(),
    search({ top: true }),
    keymap.of([...closeBracketsKeymap, ...completionKeymap, ...defaultKeymap, ...historyKeymap, ...searchKeymap, ...foldKeymap]),
    ViewPlugin.define((view) => {
      // Tab indents while editing; after Escape the next one leaves the editor,
      // unless that Escape closed the completions or dropped a selection.
      let leaves = false
      const handler = (e: KeyboardEvent) => {
        if (!view.hasFocus || !view.state.facet(EditorView.editable)) return
        if (e.key === 'Escape') {
          leaves = completionStatus(view.state) === null
        } else if (e.key !== 'Tab' && !['Shift', 'Control', 'Alt', 'Meta'].includes(e.key)) {
          leaves = false
        }
        if (e.key === 'Tab' && leaves) {
          leaves = false
        } else if (e.key === 'Tab') {
          e.preventDefault()
          e.stopImmediatePropagation()
          if (e.shiftKey) {
            indentLess(view)
          } else {
            indentMore(view)
          }
        }
      }
      view.dom.ownerDocument.addEventListener('keydown', handler, true)
      return {
        update(u) {
          if (u.docChanged || u.selectionSet) leaves = false
        },
        destroy() {
          view.dom.ownerDocument.removeEventListener('keydown', handler, true)
        },
      }
    }),
    tooltips({ parent: document.body }),
    cmEditorTheme,
  ]
  if (opts?.lineWrapping !== false) {
    exts.push(EditorView.lineWrapping)
  }
  if (opts?.rainbowIndent !== false) {
    exts.push(rainbowIndentTheme, rainbowIndent)
  }
  return exts
}
