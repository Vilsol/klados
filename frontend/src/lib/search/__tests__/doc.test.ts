import {describe, expect, it} from "vitest";
import doc from "../../../../../docs/SEARCH.md?raw";
import {FilterTerm_Field} from "../../../gen/klados/v1/realtime_pb";
import {type FilterTermInit, filterColumns, filterTerms} from "../../realtime/search";
import {parseSearch} from "../parser";

// internal/ui/search/doc_test.go holds the native client to the same document.

const NO_ROW = /\n(?!\|)/;

/** The rows of the tables below a heading, by table. */
function tables(heading: string): string[][][] {
  const text = doc.split(`\n${heading}\n`)[1].split("\n#")[0];
  return text
    .split(NO_ROW)
    .map((part) => part.split("\n").filter((line) => line.startsWith("|") && !line.startsWith("|---")))
    .filter((lines) => lines.length > 0)
    .map((lines) =>
      lines.map((line) =>
        line
          .split("|")
          .slice(1, -1)
          .map((cell) => cell.trim()),
      ),
    );
}

const code = (cell: string) => [...cell.matchAll(/`([^`]+)`/g)].map((m) => m[1]);

describe("docs/SEARCH.md", () => {
  const [[head, ...pods], [, ...examples]] = tables("## Examples");
  const columns = filterColumns(head.slice(4).map((name) => ({id: name, name, renderType: "text"})));

  function holds(pod: string[], t: FilterTermInit): boolean {
    const [name, namespace] = pod;
    const has = (cell: string) => code(cell).some((pair) => pair === t.value || pair.split("=")[0] === t.value);
    switch (t.field) {
      case FilterTerm_Field.NAME:
        return name.includes((t.value ?? "").toLowerCase());
      case FilterTerm_Field.NAMESPACE:
        return namespace === t.value;
      case FilterTerm_Field.LABEL:
        return has(pod[2]);
      case FilterTerm_Field.ANNOTATION:
        return has(pod[3]);
      default:
        return (t.values ?? []).includes(pod[head.indexOf(t.key ?? "")]);
    }
  }

  it.each(examples)("%s", (query, found) => {
    const terms = filterTerms(parseSearch(code(query)[0]), columns);
    expect(terms).not.toHaveLength(0);
    const rows = pods.filter((pod) => terms.every((t) => holds(pod, t) !== (t.negated ?? false)));
    expect(rows.map(([name]) => name).join(", ")).toBe(found);
  });

  it("asks for nothing with what it cannot do", () => {
    for (const [query] of tables("## What it cannot do")[0].slice(1)) {
      expect(filterTerms(parseSearch(code(query)[0])), query).toEqual([]);
    }
  });
});
