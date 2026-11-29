import {create} from "@bufbuild/protobuf";
import {describe, expect, it} from "vitest";
import {WindowStateSchema} from "../../../gen/klados/v1/realtime_pb";
import {WindowModel} from "../window-model";

const state = (init: Parameters<typeof create<typeof WindowStateSchema>>[1]) => create(WindowStateSchema, init);
const row = (rowId: number, uid: string) => ({rowId, uid});

describe("WindowModel", () => {
  it("drops states of older revisions and reports missing rows", () => {
    const m = new WindowModel();
    expect(m.apply(state({queryRev: 2, total: 2, rowIds: [1, 2], rows: [row(1, "a"), row(2, "b")]})).missing).toEqual([]);
    expect(m.apply(state({queryRev: 1, rowIds: [9]})).applied).toBe(false);
    expect(m.rowAt(1)?.uid).toBe("b");
    expect(m.apply(state({queryRev: 2, rowIds: [2, 3], forgetRowIds: [1]})).missing).toEqual([3]);
    expect(m.rows.has(1)).toBe(false);
  });

  it("a newer revision replaces the cache", () => {
    const m = new WindowModel();
    m.apply(state({queryRev: 1, rowIds: [1], rows: [row(1, "a")]}));
    m.apply(state({queryRev: 2, rowIds: [5], rows: [row(5, "e")]}));
    expect([...m.rows.keys()]).toEqual([5]);
  });

  it("scroll correction follows the anchor row, not the offset", () => {
    const m = new WindowModel();
    m.apply(state({queryRev: 1, offset: 10, rowIds: [1, 2, 3], rows: [row(1, "a"), row(2, "b"), row(3, "c")]}));
    const r = m.apply(state({queryRev: 1, offset: 12, rowIds: [9, 1, 2], rows: [row(9, "z")], anchorRowId: 2, forgetRowIds: [3]}));
    expect(r.scrollRows).toBe(3);
  });
});
