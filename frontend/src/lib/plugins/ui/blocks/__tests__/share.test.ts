import {describe, expect, it} from "vitest";
import {share, uniqueKeys} from "../share";

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T;
const model = () => ({
  blocks: [
    {t: "text", k: "a", text: "one"},
    {t: "section", k: "b", blocks: [{t: "text", k: "b.0", text: "two"}, {t: "text", k: "b.1", text: "three"}]},
    {t: "fields", k: "c", items: [{label: "X", value: {t: "text", text: "1"}}, {label: "Y", value: {t: "text", text: "2"}}]},
  ],
});

describe("share", () => {
  it("returns the previous model when nothing changed", () => {
    const prev = model();
    expect(share(prev, clone(prev))).toBe(prev);
  });

  it("replaces only the path to a change", () => {
    const prev = model();
    const next = clone(prev);
    (next.blocks[1]?.blocks?.[1] as {text: string}).text = "new";
    const got = share(prev, next);
    expect(got).toEqual(next);
    expect(got.blocks[0]).toBe(prev.blocks[0]);
    expect(got.blocks[2]).toBe(prev.blocks[2]);
    expect(got.blocks[1]).not.toBe(prev.blocks[1]);
    expect(got.blocks[1]?.blocks?.[0]).toBe(prev.blocks[1]?.blocks?.[0]);
  });

  it("follows nodes by key and fields by label when their places change", () => {
    const prev = model();
    const next = clone(prev);
    next.blocks.unshift({t: "text", k: "new", text: "first"});
    next.blocks[3]?.items?.shift();
    const got = share(prev, next);
    expect(got).toEqual(next);
    expect(got.blocks[1]).toBe(prev.blocks[0]);
    expect(got.blocks[3]?.items?.[0]).toBe(prev.blocks[2]?.items?.[1]);
  });

  it("sees removed attributes, changed types and nulls", () => {
    for (const [prev, next] of [
      [{a: 1, b: 2}, {a: 1}],
      [{a: undefined}, {b: 1}],
      [{a: [1]}, {a: {0: 1}}],
      [{a: null}, {a: {}}],
      [{a: {}}, {a: null}],
      [[1, 2], [1]],
    ]) {
      expect(share(prev, next)).toEqual(next);
      expect(share(prev, next)).not.toBe(prev);
    }
  });
});

it("uniqueKeys numbers repeated names", () => {
  expect(uniqueKeys(["a", "b", "a", "a~2", "a"], (x) => x)).toEqual(["a", "b", "a~2", "a~2~2", "a~3"]);
});
