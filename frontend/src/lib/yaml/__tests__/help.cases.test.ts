// The places of testdata/yaml-completion, in the web app's editor: what the server says of each is in
// answers.json, which the test of the native client's editor writes (internal/ui/editor/schema).
import {acceptCompletion, completionStatus, currentCompletions, setSelectedCompletion, startCompletion} from "@codemirror/autocomplete";
import {EditorState} from "@codemirror/state";
import {EditorView} from "@codemirror/view";
import {cmYamlExtensions} from "@klados/ui";
import {expect, it, vi} from "vitest";
import saved from "../../../../../testdata/yaml-completion/answers.json" with {type: "json"};
import table from "../../../../../testdata/yaml-completion/cases.json" with {type: "json"};
import type {Answer, Question} from "../ask";
import {yamlHelp} from "../help";

interface Case {
  name: string;
  text: string[];
  offers: string[];
  take?: string;
  gives?: string[];
}

const answers = saved as Record<string, Answer>;

it.each(table.cases as Case[])("$name", async ({name, text, offers, take, gives}) => {
  const [before, after] = text.join("\n").split("§");
  const asked: Question[] = [];
  const view = new EditorView({
    parent: document.body,
    state: EditorState.create({
      doc: before + after,
      selection: {anchor: before.length},
      extensions: cmYamlExtensions({
        lang: yamlHelp({
          ask: async (q) => {
            asked.push(q);
            return answers[name];
          },
        }),
      }),
    }),
  });
  view.focus();
  startCompletion(view);
  await vi.waitFor(() => expect(completionStatus(view.state)).not.toBe("pending"));
  // On a slow machine the text is linted by now, too.
  expect(asked.filter(({type}) => type !== "lint")).toEqual([{type: "complete", text: before, rest: after}]);
  expect(currentCompletions(view.state).map((o) => o.label)).toEqual(offers);
  if (take) {
    view.dispatch({effects: setSelectedCompletion(offers.indexOf(take))});
    await vi.waitFor(() => expect(acceptCompletion(view)).toBe(true));
    const {head} = view.state.selection.main;
    expect(`${view.state.sliceDoc(0, head)}§${view.state.sliceDoc(head)}`).toBe(gives?.join("\n"));
  }
  view.destroy();
});
