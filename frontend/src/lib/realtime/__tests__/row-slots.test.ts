import {describe, expect, it} from "vitest";
import {RowSlots} from "../row-slots";

describe("RowSlots", () => {
  it("keeps a key's slot wherever it moves", () => {
    const s = new RowSlots();
    expect(s.assign(["a", "b", "c"])).toEqual([0, 1, 2]);
    expect(s.assign(["x", "a", "b", "c"])).toEqual([3, 0, 1, 2]);
    expect(s.assign(["c", "b", "a"])).toEqual([2, 1, 0]);
  });

  it("gives a key that scrolls in the slot of one that scrolled out", () => {
    const s = new RowSlots();
    s.assign(["a", "b", "c", "d"]);
    expect(s.assign(["c", "d", "e", "f"])).toEqual([2, 3, 0, 1]);
    expect(s.assign(["#9", "#10", "e", "f"])).toEqual([2, 3, 0, 1]);
  });

  it("hands back the same object for a row whose index and slot did not change", () => {
    const s = new RowSlots();
    const key = (i: number) => `r${i}`;
    const first = s.place([10, 11, 12], key);
    const next = s.place([11, 12, 13], key);
    expect(next[0]).toBe(first[1]);
    expect(next[1]).toBe(first[2]);
    expect(next[2]).toEqual({index: 13, slot: first[0]?.slot});
    // Rows inserted above: same rows, new indices.
    const shifted = s.place([11, 12, 13], (i) => `r${i - 1}`);
    expect(shifted.map((r) => r.slot)).toEqual([first[0]?.slot, first[1]?.slot, first[2]?.slot]);
    expect(shifted[1]).not.toBe(next[0]);
  });

  it("never hands out a slot twice, even for a repeated key", () => {
    const s = new RowSlots();
    s.assign(["a", "b"]);
    const slots = s.assign(["a", "a", "b", ""]);
    expect(new Set(slots).size).toBe(4);
    expect(slots.slice(0, 1)).toEqual([0]);
  });
});
