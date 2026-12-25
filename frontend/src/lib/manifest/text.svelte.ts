import {cmYamlExtensions} from "@klados/ui";
import {yaml} from "@codemirror/lang-yaml";
import {Compartment, EditorState, type Extension} from "@codemirror/state";
import {EditorView} from "@codemirror/view";
import {untrack} from "svelte";
import {confirmKey} from "$lib/utils/editor-dialog";
import {type TextRequest, YamlSocket} from "$lib/yaml/ask";
import {yamlHelp} from "$lib/yaml/help";

const LOCKED = [EditorState.readOnly.of(true), EditorView.editable.of(false)];

/** The text of an open dialog, in its editor. */
export class ManifestText {
  value = $state("");
  readonly empty = $derived(!this.value.trim());
  /** The text as it was before the user wrote in it. */
  #given = $state("");
  /** Something that the user wrote would be lost with it. */
  readonly written = $derived(this.value !== this.#given && !this.empty);

  #view: EditorView | undefined;
  readonly #lock = new Compartment();
  readonly #helped = new Compartment();
  #help: Extension = [];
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
            ...cmYamlExtensions({lang: yaml()}),
            this.#lock.of(this.#locked ? LOCKED : []),
            this.#helped.of(this.#help),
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

  /** Has the server help with writing it, until what it returns is called. */
  helpedFor(of: TextRequest): () => void {
    this.#helpWith(yamlHelp(new YamlSocket(of)));
    return () => this.#helpWith([]);
  }

  #helpWith(to: Extension) {
    this.#help = to;
    this.#view?.dispatch({effects: this.#helped.reconfigure(to)});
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
