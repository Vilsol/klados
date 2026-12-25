import {cmYamlExtensions} from "@klados/ui";
import {yaml} from "@codemirror/lang-yaml";
import {linter} from "@codemirror/lint";
import {Compartment, EditorState, type Extension, StateEffect, type Text} from "@codemirror/state";
import {EditorView} from "@codemirror/view";
import {untrack} from "svelte";
import {confirmKey} from "$lib/utils/editor-dialog";
import {type Mark, ManifestChecks} from "./checks";
import type {DraftRequest} from "./draft.svelte";

const LOCKED = [EditorState.readOnly.of(true), EditorView.editable.of(false)];

/** There is more to say of the text than when it was looked at. */
const looksAgain = StateEffect.define();

function inText(doc: Text, {line, text}: Mark) {
  const {from, to, text: all} = doc.line(Math.min(Math.max(line, 1), doc.lines));
  return {from: from + all.length - all.trimStart().length, to, severity: "error" as const, message: text};
}

/** The text of an open dialog, in its editor. */
export class ManifestText {
  value = $state("");
  readonly empty = $derived(!this.value.trim());
  /** The text as it was before the user wrote in it. */
  #given = $state("");
  /** Something that the user wrote would be lost with it. */
  readonly written = $derived(this.value !== this.#given && !this.empty);

  #view: EditorView | undefined;
  readonly #language = new Compartment();
  readonly #lock = new Compartment();
  readonly #marks = new Compartment();
  #lang: Extension = yaml();
  #linter: Extension = [];
  #locked = false;

  /** An attachment: the editor is in the element. */
  readonly editor = (parent: HTMLElement) =>
    untrack(() => {
      const view = new EditorView({
        parent,
        state: EditorState.create({
          doc: this.value,
          extensions: [
            confirmKey,
            ...cmYamlExtensions({lang: this.#language.of(this.#lang)}),
            this.#lock.of(this.#locked ? LOCKED : []),
            this.#marks.of(this.#linter),
            EditorView.updateListener.of((update) => {
              if (update.docChanged) {
                this.value = update.state.doc.toString();
              }
            }),
          ],
        }),
      });
      this.#view = view;
      return () => {
        this.#view = undefined;
        view.destroy();
      };
    });

  /** Puts a text of the user's in its place, from the clipboard or a file. Undo brings back what was there. */
  replace(text: string) {
    const view = this.#view;
    if (view) {
      view.dispatch({changes: {from: 0, to: view.state.doc.length, insert: text}});
    } else {
      this.value = text;
    }
  }

  /** Puts a text in its place that nobody wrote, such as a template. */
  give(text: string) {
    untrack(() => {
      if (text !== this.value) {
        this.replace(text);
      }
      this.#given = this.value;
    });
  }

  /** Has the editor read it as something else than plain YAML, such as that of a kind. */
  readAs(lang?: Extension) {
    this.#lang = lang ?? yaml();
    this.#view?.dispatch({effects: this.#language.reconfigure(this.#lang)});
  }

  /** Marks what the server finds wrong with the text while it is written, until what it returns is called. */
  checkedFor(of: Omit<DraftRequest, "text">): () => void {
    const checks = new ManifestChecks(of, () => this.#view?.dispatch({effects: looksAgain.of(null)}));
    this.#lintWith(
      linter(async ({state: {doc}}) => (await checks.find(doc.toString())).map((mark) => inText(doc, mark)), {
        needsRefresh: (update) => update.transactions.some((t) => t.effects.some((e) => e.is(looksAgain))),
      }),
    );
    return () => {
      checks.close();
      this.#lintWith([]);
    };
  }

  #lintWith(to: Extension) {
    this.#linter = to;
    this.#view?.dispatch({effects: this.#marks.reconfigure(to)});
  }

  /** While it is locked the user can read it only. */
  lock(on: boolean) {
    this.#locked = on;
    this.#view?.dispatch({effects: this.#lock.reconfigure(on ? LOCKED : [])});
  }

  /** Gives it the keyboard, unless it is locked. */
  focus(): boolean {
    if (!this.#locked) {
      this.#view?.focus();
    }
    return !this.#locked;
  }

  goTo(line: number) {
    const view = this.#view;
    if (view && line <= view.state.doc.lines) {
      view.dispatch({selection: {anchor: view.state.doc.line(line).from}, scrollIntoView: true});
    }
  }
}
