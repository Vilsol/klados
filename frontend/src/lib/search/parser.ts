import {parse, type TParsedTerm} from "@muhgholy/search-query-parser";

export interface SearchTerm {
  type: string;
  value: string;
  negated: boolean;
}

const KLADOS_OPTIONS = {
  operators: [
    {name: "label", aliases: ["l"], type: "string" as const, allowNegation: true},
    {name: "annotation", aliases: ["ann"], type: "string" as const, allowNegation: true},
    {name: "name", aliases: ["n"], type: "string" as const, allowNegation: true},
    {name: "namespace", aliases: ["ns"], type: "string" as const, allowNegation: true},
    {name: "column", aliases: ["col"], type: "string" as const, allowNegation: true},
  ],
  operatorsAllowed: ["label", "annotation", "name", "namespace", "column"],
};

// The library is made for mail: it throws on its own qualifiers ("is:x"), which are
// text here, and never returns from a negated group ("-(a b)"). MARK makes the first
// unknown to it and parts the second.
const MARK = "\uE000";
const QUALIFIERS = new Set(["tag", ...KLADOS_OPTIONS.operators.flatMap((o) => [o.name, ...o.aliases])].flatMap((q) => [`${q}:`, `-${q}:`]));
const WORDS = /[^\s"'():]+:?/g;

function mark(input: string): string {
  return input
    .replace(WORDS, (word) => (word.endsWith(":") && !QUALIFIERS.has(word.toLowerCase()) ? `${word.slice(0, -1)}${MARK}:` : word))
    .replaceAll("-(", `-${MARK} (`);
}

/** A qualifier's value as the parser reads it back: quotes have no escapes there. */
export function quoted(value: string): string {
  if (!/[\s"'(),]/.test(value)) {
    return value;
  }
  return value.includes('"') ? `'${value}'` : `"${value}"`;
}

export function parseSearch(input: string): SearchTerm[] {
  if (!input.trim()) {
    return [];
  }

  const parsed = parse(mark(input), KLADOS_OPTIONS);

  return parsed
    .filter((term: TParsedTerm) => term.value !== MARK)
    .map((term: TParsedTerm) => ({
      type: term.type,
      value: term.value.replaceAll(`${MARK} (`, "(").replaceAll(MARK, ""),
      negated: term.negated,
    }));
}
