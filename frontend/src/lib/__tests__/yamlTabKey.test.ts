import {completionStatus, startCompletion} from "@codemirror/autocomplete";
import {EditorState} from "@codemirror/state";
import {EditorView} from "@codemirror/view";
import {afterEach, beforeEach, describe, expect, it} from "vitest";
import {cmYamlExtensions} from "../../../../packages/ui/src/lib/cm-yaml-setup";

let view: EditorView;

beforeEach(() => {
  view = new EditorView({
    state: EditorState.create({
      doc: "a: 1\nb: 2\n",
      extensions: [cmYamlExtensions(), EditorState.languageData.of(() => [{autocomplete: () => ({from: 0, options: [{label: "apiVersion"}]})}])],
    }),
    parent: document.body,
  });
  view.focus();
});

afterEach(() => view.destroy());

/** Presses a key in the editor; whether the browser may still act on it, which for Tab moves the focus. */
function press(key: string): boolean {
  return view.contentDOM.dispatchEvent(new KeyboardEvent("keydown", {key, bubbles: true, cancelable: true}));
}

describe("Tab in the YAML editor", () => {
  it("indents", () => {
    expect(press("Tab")).toBe(false);
    expect(view.state.doc.line(1).text).toBe("  a: 1");
  });

  it("leaves after Escape, once", () => {
    press("Escape");
    expect(press("Tab")).toBe(true);
    expect(view.state.doc.line(1).text).toBe("a: 1");
    expect(press("Tab")).toBe(false);
  });

  it("indents after an Escape that closed the completions", () => {
    startCompletion(view);
    expect(completionStatus(view.state)).not.toBeNull();
    press("Escape");
    expect(press("Tab")).toBe(false);
    expect(view.state.doc.line(1).text).toBe("  a: 1");
  });

  it("indents again once the cursor moved", () => {
    press("Escape");
    view.dispatch({selection: {anchor: 6}});
    expect(press("Tab")).toBe(false);
  });
});
