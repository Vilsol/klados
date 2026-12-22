// The editor of a code input: the app's editor theme and schema support around
// a text that belongs to the form. Loaded when the first one is drawn.
import {autocompletion, closeBrackets, closeBracketsKeymap, completionKeymap, completionStatus} from "@codemirror/autocomplete";
import {defaultKeymap, history, historyKeymap, indentLess, indentMore} from "@codemirror/commands";
import {json, jsonParseLinter} from "@codemirror/lang-json";
import {yaml} from "@codemirror/lang-yaml";
import {bracketMatching, defaultHighlightStyle, foldGutter, foldKeymap, syntaxHighlighting} from "@codemirror/language";
import {linter} from "@codemirror/lint";
import {search, searchKeymap, searchPanelOpen} from "@codemirror/search";
import {Compartment, EditorState, type Extension} from "@codemirror/state";
import {oneDarkHighlightStyle} from "@codemirror/theme-one-dark";
import {EditorView, hoverTooltip, keymap, lineNumbers, tooltips, ViewPlugin} from "@codemirror/view";
import {cmEditorTheme} from "@klados/ui";
import {handleRefresh, stateExtensions} from "codemirror-json-schema";
import {yamlSchemaHover, yamlSchemaLinter} from "codemirror-json-schema/yaml";
import {yamlSchemaCompletion} from "codemirror-yaml-completion";

export interface EditorOptions {
  language: string;
  schema?: Record<string, unknown>;
  dark: boolean;
  readonly: boolean;
  /** Attributes of the element that takes the focus. */
  attrs: Record<string, string>;
}

export interface CodeEditor {
  set: (o: EditorOptions) => void;
  destroy: () => void;
}

function language({language: lang, schema}: EditorOptions): Extension {
  if (lang === "json") {
    return [json(), linter(jsonParseLinter())];
  }
  if (lang !== "yaml") {
    return [];
  }
  if (!schema) {
    return yaml();
  }
  try {
    const s = schema as Parameters<typeof stateExtensions>[0];
    return [
      yaml(),
      linter(yamlSchemaLinter(), {needsRefresh: handleRefresh}),
      hoverTooltip(yamlSchemaHover()),
      stateExtensions(s),
      yamlSchemaCompletion(schema as Parameters<typeof yamlSchemaCompletion>[0]),
    ];
  } catch {
    // A schema the library cannot read only costs its help.
    return yaml();
  }
}

/**
 * Tab indents and Escape lets go: the next Tab leaves the editor, so that a
 * form can be used by keyboard alone. On the document in the capture phase,
 * because the desktop webview moves the focus before the editor sees Tab.
 */
const tabKeys = ViewPlugin.define((view) => {
  let leaving = false;
  const doc = view.dom.ownerDocument;
  const onKey = (e: KeyboardEvent) => {
    if (!view.hasFocus) {
      leaving = false;
      return;
    }
    if (e.key === "Escape") {
      const inner = completionStatus(view.state) !== null || searchPanelOpen(view.state);
      if (!inner && !leaving) {
        leaving = true;
        // The dialog around the form closes on the next Escape, not on this one.
        e.preventDefault();
        e.stopImmediatePropagation();
      }
      return;
    }
    if (e.key === "Tab" && !leaving && !view.state.readOnly) {
      e.preventDefault();
      e.stopImmediatePropagation();
      (e.shiftKey ? indentLess : indentMore)(view);
    }
    if (e.key !== "Shift") {
      leaving = false;
    }
  };
  doc.addEventListener("keydown", onKey, true);
  return {destroy: () => doc.removeEventListener("keydown", onKey, true)};
});

export function createEditor(parent: HTMLElement, text: string, options: EditorOptions, onchange: (text: string) => void): CodeEditor {
  const variable = new Compartment();
  const extensions = (o: EditorOptions): Extension => [
    language(o),
    syntaxHighlighting(o.dark ? oneDarkHighlightStyle : defaultHighlightStyle),
    EditorState.readOnly.of(o.readonly),
    EditorView.contentAttributes.of(o.attrs),
  ];
  const view = new EditorView({
    parent,
    state: EditorState.create({
      doc: text,
      extensions: [
        lineNumbers(),
        foldGutter(),
        history(),
        closeBrackets(),
        bracketMatching(),
        autocompletion(),
        search({top: true}),
        keymap.of([...closeBracketsKeymap, ...completionKeymap, ...defaultKeymap, ...historyKeymap, ...searchKeymap, ...foldKeymap]),
        tabKeys,
        cmEditorTheme,
        tooltips({position: "fixed", parent: parent.ownerDocument.body}),
        EditorView.lineWrapping,
        variable.of(extensions(options)),
        EditorView.updateListener.of((u) => {
          if (u.docChanged) {
            onchange(u.state.doc.toString());
          }
        }),
      ],
    }),
  });
  return {
    set: (o) => view.dispatch({effects: variable.reconfigure(extensions(o))}),
    destroy: () => view.destroy(),
  };
}
