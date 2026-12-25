<script lang="ts">
  import {cmEditorTheme} from "@klados/ui";
  import {EditorState, RangeSetBuilder} from "@codemirror/state";
  import {Decoration, type DecorationSet, EditorView} from "@codemirror/view";
  import {untrack} from "svelte";

  /** text has a line for each, which begins with "+", "-", " ", or "@" for a gap. */
  let {text, label}: {text: string; label: string} = $props();

  const LINES: Record<string, Decoration> = {
    "+": Decoration.line({class: "bg-success/15"}),
    "-": Decoration.line({class: "bg-destructive/15"}),
    "@": Decoration.line({class: "text-muted"}),
  };

  // Only of what is on screen: a definition of a kind has tens of thousands of lines.
  function marked(view: EditorView): DecorationSet {
    const out = new RangeSetBuilder<Decoration>();
    for (const {from, to} of view.visibleRanges) {
      for (let at = from; at <= to; ) {
        const line = view.state.doc.lineAt(at);
        const mark = LINES[line.text[0]];
        if (mark) {
          out.add(line.from, line.from, mark);
        }
        at = line.to + 1;
      }
    }
    return out.finish();
  }

  function shows(el: HTMLElement) {
    $effect(() => {
      const view = new EditorView({
        parent: el,
        state: EditorState.create({
          doc: text,
          extensions: [
            cmEditorTheme,
            EditorState.readOnly.of(true),
            EditorView.lineWrapping,
            EditorView.contentAttributes.of({"aria-label": untrack(() => label)}),
            EditorView.decorations.of(marked),
          ],
        }),
      });
      return () => view.destroy();
    });
  }
</script>

<div use:shows class="h-full min-h-0 overflow-hidden"></div>
