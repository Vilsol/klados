import type {CompletionContext, CompletionResult} from "@codemirror/autocomplete";
import {linter} from "@codemirror/lint";
import {EditorState, type Extension, StateEffect, type Text} from "@codemirror/state";
import {EditorView, hoverTooltip, ViewPlugin} from "@codemirror/view";
import type {Mark, Offer, YamlHelper} from "./ask";

/** Whether the letters of part are in name, in their order. */
function has(name: string, part: string): boolean {
  let at = 0;
  for (const c of part) {
    at = name.indexOf(c, at) + 1;
    if (at === 0) {
      return false;
    }
  }
  return true;
}

/**
 * What is left of the offers for what is typed, in the order in which it is shown: Popup of
 * internal/ui/editor. Nothing if one is left and it is typed in full.
 */
export function offersFor(offers: Offer[], typed: string): Offer[] {
  if (/[\n:]/.test(typed)) {
    return [];
  }
  const low = typed.replace(/^["']+|["']+$/g, "").toLowerCase();
  const left = offers
    .map((offer) => {
      const name = offer.label.toLowerCase();
      const rank = [name.startsWith(low), name.includes(low), has(name, low)].indexOf(true);
      return {offer, rank, order: offer.required ? 0 : 1};
    })
    .filter(({rank}) => rank >= 0)
    .sort((a, b) => a.rank - b.rank || a.order - b.order || (a.offer.label < b.offer.label ? -1 : 1))
    .map(({offer}) => offer);
  return left.length === 1 && left[0].insert.toLowerCase() === typed.toLowerCase() ? [] : left;
}

/** There is more to say of the text than when it was linted. */
const looksAgain = StateEffect.define();

const written = (state: EditorState) => state.facet(EditorView.editable) && !state.readOnly;

function inText(doc: Text, {line, from, to, text, warning}: Mark) {
  const at = doc.line(Math.min(line, doc.lines));
  const place = (col: number) => Math.min(at.from + col, at.to);
  return {from: place(from), to: place(to), severity: warning ? ("warning" as const) : ("error" as const), message: text};
}

const URLS = /(https?:\/\/[^\s"'<>()]*[^\s"'<>().,;:])/;

function described(says: string, open?: (url: string) => void): HTMLElement {
  const dom = document.createElement("div");
  dom.className = "cm-yaml-says";
  for (const [n, part] of says.split(URLS).entries()) {
    if (n % 2 === 0) {
      dom.append(part);
      continue;
    }
    const link = document.createElement("a");
    Object.assign(link, {href: part, textContent: part, target: "_blank", rel: "noopener noreferrer"});
    if (open) {
      link.onclick = (e) => {
        e.preventDefault();
        open(part);
      };
    }
    dom.append(link);
  }
  return dom;
}

const looks = EditorView.baseTheme({
  ".cm-yaml-says": {
    maxWidth: "min(480px, 90vw)",
    maxHeight: "50vh",
    overflow: "auto",
    padding: "6px 8px",
    whiteSpace: "pre-wrap",
    overflowWrap: "anywhere",
  },
  ".cm-yaml-says a": {color: "var(--color-accent)", textDecoration: "underline"},
  ".cm-completionInfo": {whiteSpace: "pre-wrap"},
});

/** Marks, completions and what a field is, for an editor of YAML and until it goes. */
export function yamlHelp(helper: YamlHelper): Extension {
  // Where the completions ended with what was typed. The editor asks once more then.
  let ended = -1;

  function show(offers: Offer[], from: number, to: number, typed: string): CompletionResult | null {
    const left = offersFor(offers, typed);
    if (left.length === 0) {
      return null;
    }
    return {
      from,
      to,
      filter: false,
      options: left.map(({label, insert, detail = "", doc, required}) => ({
        label,
        apply: insert,
        type: detail === "enum" || detail === "boolean" ? "enum" : "property",
        detail: [detail, ...(required ? ["required"] : [])].filter(Boolean).join(", "),
        info: doc || undefined,
      })),
      update: (_, start, end, {state, pos}) => {
        const next = show(offers, start, end, state.sliceDoc(start, pos));
        ended = next ? -1 : pos;
        return next;
      },
    };
  }

  async function complete({state, pos, explicit}: CompletionContext): Promise<CompletionResult | null> {
    const over = ended === pos;
    ended = -1;
    if (over || !written(state) || !(explicit || /\S/.test(state.sliceDoc(Math.max(0, pos - 1), pos)))) {
      return null;
    }
    const answer = await helper.ask({type: "complete", text: state.sliceDoc(0, pos), rest: state.sliceDoc(pos)});
    const {offers = [], before = "", after = ""} = answer ?? {};
    // Nothing comes by itself but for a word.
    return explicit || before ? show(offers, pos - before.length, pos + after.length, before) : null;
  }

  return [
    looks,
    linter(
      async ({state}) => {
        const answer = written(state) ? await helper.ask({type: "lint", text: state.doc.toString()}) : undefined;
        return (answer?.marks ?? []).map((mark) => inText(state.doc, mark));
      },
      {
        needsRefresh: (u) =>
          written(u.startState) !== written(u.state) || u.transactions.some((t) => t.effects.some((e) => e.is(looksAgain))),
      },
    ),
    hoverTooltip(async ({state}, pos) => {
      const word = state.wordAt(pos);
      if (!word) {
        return null;
      }
      const answer = await helper.ask({type: "hover", text: state.sliceDoc(0, pos), rest: state.sliceDoc(pos)});
      const says = answer?.says;
      return says ? {pos: word.from, end: word.to, create: () => ({dom: described(says, helper.open)})} : null;
    }),
    EditorState.languageData.of(() => [{autocomplete: complete}]),
    ViewPlugin.define((view) => {
      helper.news = () => view.dispatch({effects: looksAgain.of(null)});
      return {destroy: () => helper.close?.()};
    }),
  ];
}
