import {jsonLanguage} from "@codemirror/lang-json";
import {yamlLanguage} from "@codemirror/lang-yaml";
import {type Language, StreamLanguage} from "@codemirror/language";
import {properties} from "@codemirror/legacy-modes/mode/properties";
import {shell} from "@codemirror/legacy-modes/mode/shell";
import {toml} from "@codemirror/legacy-modes/mode/toml";

// Code as coloured pieces per line: the editor's parsers without the editor.
// A CodeMirror view per code block keeps only the lines on screen in the
// document, so find-in-page, screen readers and a selection over a long text
// miss the rest, and a new text drops the reader's place.

export interface Piece {
  text: string;
  class?: string;
}
export type Line = Piece[];

const KEY = "text-accent";
const STRING = "text-success";
const ATOM = "text-warning";
const COMMENT = "text-muted italic";

/** Node names of the YAML and JSON grammars, and the token names of the stream modes. */
const CLASSES: Record<string, string> = {
  Key: KEY,
  PropertyName: KEY,
  property: KEY,
  propertyName: KEY,
  def: KEY,
  header: KEY,
  QuotedLiteral: STRING,
  BlockLiteralContent: STRING,
  String: STRING,
  string: STRING,
  quote: STRING,
  Number: ATOM,
  True: ATOM,
  False: ATOM,
  Null: ATOM,
  number: ATOM,
  atom: ATOM,
  keyword: ATOM,
  builtin: ATOM,
  Anchor: ATOM,
  Alias: ATOM,
  Tag: ATOM,
  Comment: COMMENT,
  comment: COMMENT,
};
const YAML_ATOM = /^(?:true|false|null|~|[-+]?(?:\d[\d_]*\.?\d*|\.\d+)(?:[eE][-+]?\d+)?)$/;

const LANGUAGES: Record<string, Language> = {
  yaml: yamlLanguage,
  json: jsonLanguage,
  toml: StreamLanguage.define(toml),
  ini: StreamLanguage.define(properties),
  shell: StreamLanguage.define(shell),
};

/** Longer texts are drawn without colours: parsing them would hold up the page. */
const MAX_COLOURED = 100_000;

export function highlight(text: string, language?: string): Line[] {
  const plain = text.split("\n");
  const lang = Object.hasOwn(LANGUAGES, language ?? "") ? LANGUAGES[language as string] : undefined;
  if (!lang || text.length > MAX_COLOURED) {
    return plain.map((line) => (line ? [{text: line}] : []));
  }

  const lines: Line[] = [[]];
  let done = 0;
  const push = (to: number, cls?: string) => {
    if (to <= done) {
      return;
    }
    text
      .slice(done, to)
      .split("\n")
      .forEach((part, i) => {
        if (i > 0) {
          lines.push([]);
        }
        if (part) {
          lines.at(-1)?.push(cls ? {text: part, class: cls} : {text: part});
        }
      });
    done = to;
  };

  lang.parser.parse(text).iterate({
    enter(node) {
      let cls = CLASSES[node.name];
      if (node.name === "Literal" && YAML_ATOM.test(text.slice(node.from, node.to))) {
        cls = ATOM;
      }
      if (!cls || node.from < done) {
        return;
      }
      push(node.from);
      push(node.to, cls);
      return false;
    },
  });
  push(text.length);
  return lines;
}

export const lineText = (line: Line): string => line.map((p) => p.text).join("");

/** The break that ends a text starts no line of its own. */
export const withoutLastBreak = (text = ""): string => (text.endsWith("\n") ? text.slice(0, -1) : text);

const MAX_HEAD = 16 << 10;

/** The first lines of a text, and no more of a line than can be shown at once. */
export function beginning(text: string, lines: number): string {
  let end = 0;
  for (let i = 0; i < lines && end < MAX_HEAD; i++) {
    const at = text.indexOf("\n", end);
    if (at < 0) {
      end = text.length;
      break;
    }
    end = at + 1;
  }
  return text.slice(0, Math.min(end, MAX_HEAD));
}

export function lineCount(text: string): number {
  let n = 1;
  for (let at = text.indexOf("\n"); at >= 0; at = text.indexOf("\n", at + 1)) {
    n++;
  }
  return n;
}
