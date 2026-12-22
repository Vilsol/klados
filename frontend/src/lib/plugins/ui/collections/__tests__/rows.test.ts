import {describe, expect, it} from "vitest";
import type {TableRow, Value} from "../../model";
import {missingRows, rowIdentity, searched, sortable, sorted} from "../rows";

const row = (k: string, sort: string | number | boolean | null, text = String(sort)): TableRow => ({k, cells: [{t: "text", text, sort}]});
const keys = (rows: TableRow[]) => rows.map((r) => r.k);

describe("rows", () => {
  it("sorts numbers by size, names with numbers as people read them, nothing last", () => {
    expect(keys(sorted([row("a", 10), row("b", null), row("c", 9)], 0, false))).toEqual(["c", "a", "b"]);
    expect(keys(sorted([row("a", 10), row("b", null), row("c", 9)], 0, true))).toEqual(["a", "c", "b"]);
    expect(keys(sorted([row("a", "node-10"), row("b", "node-9")], 0, false))).toEqual(["b", "a"]);
  });

  it("keeps equal rows in the order given, both ways", () => {
    const rows = [row("a", "x"), row("b", "x"), row("c", "a")];
    expect(keys(sorted(rows, 0, false))).toEqual(["c", "a", "b"]);
    expect(keys(sorted(rows, 0, true))).toEqual(["a", "b", "c"]);
  });

  it("does not sort a column without sort keys", () => {
    expect(sortable([{k: "0", cells: [{t: "icon", icon: "box"}]}], 0)).toBe(false);
    expect(sortable([row("a", null), row("b", 0)], 0)).toBe(true);
  });

  it("finds every word in any cell", () => {
    const cells: Value[] = [
      {t: "text", text: "Deployment"},
      {t: "chips", items: [{text: "web"}, {text: "Blue"}]},
    ];
    const rows = [{k: "0", cells}, row("1", "deployment")];
    expect(keys(searched(rows, "blue DEPLOY"))).toEqual(["0"]);
    expect(keys(searched(rows, " "))).toEqual(["0", "1"]);
  });

  it("does not find the text of a failed cell", () => {
    expect(searched([{k: "0", cells: [{t: "text", state: "error", error: "boom", text: "x"}]}], "x")).toEqual([]);
  });

  it("knows a row by its content when keys are positions", () => {
    const before = [row("0", "a"), row("1", "b")];
    const after = [row("0", "b")];
    expect(rowIdentity(after)(after[0])).not.toBe(rowIdentity(before)(before[0]));
    const named = [row("uid-1", "a")];
    expect(rowIdentity(named)(named[0])).toBe("");
  });

  it("counts what the host left out", () => {
    expect(missingRows({t: "table", k: "0", total: 340, rows: [row("0", "a")]})).toBe(339);
    expect(missingRows({t: "table", k: "0"})).toBe(0);
  });
});
