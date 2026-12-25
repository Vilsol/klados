import {completionStatus, currentCompletions, startCompletion} from "@codemirror/autocomplete";
import {EditorState} from "@codemirror/state";
import {EditorView} from "@codemirror/view";
import {cmYamlExtensions} from "@klados/ui";
import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {LogsSocket as Socket} from "$lib/logs/__tests__/socket";
import {type Offer, type Question, YamlSocket} from "../ask";
import {yamlHelp} from "../help";

const offers: Offer[] = [
  {label: "Always", insert: "Always", detail: "enum"},
  {label: "Never", insert: "Never", detail: "enum", doc: "Not once."},
];
const settle = (ms = 400) => new Promise((resolve) => setTimeout(resolve, ms));
let view: EditorView;

function edit(doc: string, ask: (q: Question) => Promise<object | undefined>, more: object[] = []) {
  const asked: Question[] = [];
  view = new EditorView({
    parent: document.body,
    state: EditorState.create({
      doc,
      selection: {anchor: doc.length},
      extensions: [
        cmYamlExtensions({
          lang: yamlHelp({
            ask: (q) => {
              if (q.type === "complete") {
                asked.push(q);
              }
              return ask(q);
            },
          }),
        }),
        more as never,
      ],
    }),
  });
  view.focus();
  return asked;
}
function types(text: string) {
  for (const c of text) {
    const {head} = view.state.selection.main;
    view.dispatch({changes: {from: head, insert: c}, selection: {anchor: head + 1}, userEvent: "input.type"});
  }
}
const press = (key: string) => view.contentDOM.dispatchEvent(new KeyboardEvent("keydown", {key, bubbles: true, cancelable: true}));
const shown = () => currentCompletions(view.state).map((o) => o.label);

describe("completions", () => {
  afterEach(() => view.destroy());

  it("come by themselves for a word, and not for a space, a dash or a new line", async () => {
    const asked = edit("a:", async ({text}) => ({before: /\w*$/.exec(text)?.[0], offers}));
    types(" ");
    await settle();
    expect(asked).toHaveLength(0);
    types("-");
    await settle();
    expect(completionStatus(view.state)).toBeNull();
    types(" n");
    await vi.waitFor(() => expect(shown()).toEqual(["Never"]));
    press("Escape");
    expect(completionStatus(view.state)).toBeNull();
    expect(view.state.doc.toString()).toBe("a: - n");
  });

  it("follow what is typed without asking again, and end with it", async () => {
    const asked = edit("a: ", async () => ({offers}));
    startCompletion(view);
    await vi.waitFor(() => expect(shown()).toEqual(["Always", "Never"]));
    types("e");
    expect(shown()).toEqual(["Never"]);
    types("x");
    await vi.waitFor(() => expect(completionStatus(view.state)).toBeNull());
    expect(asked).toHaveLength(1);
    // Enter is a new line again.
    press("Enter");
    expect(view.state.doc.toString()).toBe("a: ex\n");
    // And they can be asked for anew.
    startCompletion(view);
    await vi.waitFor(() => expect(shown()).toEqual(["Always", "Never"]));
  });

  it("are not there in a text that cannot be written in, and neither are marks", async () => {
    const ask = vi.fn(async () => ({offers}));
    edit("a: ", ask, [EditorView.editable.of(false)]);
    startCompletion(view);
    await settle(1000);
    expect(completionStatus(view.state)).toBeNull();
    expect(ask).not.toHaveBeenCalled();
  });
});

describe("the connection", () => {
  beforeEach(() => {
    vi.stubGlobal("WebSocket", Socket);
    Socket.all = [];
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });
  const of = {of: "object", context: "c", gvr: "core.v1.pods", kind: "Pod"} as const;

  it("begins with the first question, and says what the text is", async () => {
    const helper = new YamlSocket(of);
    expect(Socket.all).toHaveLength(0);
    const answer = helper.ask({type: "complete", text: "a", rest: "b"});
    const lint = helper.ask({type: "lint", text: "ab"});
    await settle(0);
    expect(Socket.last.url).toMatch(/\/ws\/yaml$/);
    expect(Socket.last.sent).toEqual([of, {type: "lint", text: "ab", seq: 2}, {type: "complete", text: "a", rest: "b", seq: 1}]);
    Socket.last.say({seq: 1, offers});
    Socket.last.say({seq: 2, marks: []});
    expect([await answer, await lint]).toEqual([{offers}, {marks: []}]);
    await helper.ask({type: "lint", text: "ab"});
    expect(Socket.last.sent.filter((m) => m.type === "lint")).toHaveLength(1);
  });

  it("answers the last place only, and nobody waits for one that goes, or for too long", async () => {
    vi.useFakeTimers();
    const helper = new YamlSocket(of);
    const first = helper.ask({type: "hover", text: "a"});
    const second = helper.ask({type: "complete", text: "b"});
    expect(await first).toBeUndefined();
    await vi.advanceTimersByTimeAsync(3000);
    expect(await second).toBeUndefined();
    const third = helper.ask({type: "complete", text: "c"});
    Socket.last.drop();
    expect(await third).toBeUndefined();
    void helper.ask({type: "complete", text: "d"});
    expect(Socket.all).toHaveLength(2);
    helper.close();
    expect(Socket.last.readyState).toBe(3);
  });

  it("does not take a text of megabytes with each question", async () => {
    expect(await new YamlSocket(of).ask({type: "complete", text: "a".repeat(1 << 20), rest: "b"})).toBeUndefined();
    expect(Socket.all).toHaveLength(0);
  });
});
