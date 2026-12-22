import {describe, expect, it} from "vitest";
import type {Input} from "../../model";
import {type DatetimeDraft, type Draft, draftProblem, isEmpty, type ItemDraft, type PairDraft, toDraft, toValue} from "../draft";

const input = (type: Input["type"], more: Record<string, unknown> = {}): Input =>
  ({t: "input", k: "k", id: "x", type, label: "X", ...more}) as Input;
const say = (i: Input, d: Draft) => draftProblem(i, d)?.message;

describe("drafts and values", () => {
  it("an input with no value has its type's empty value, null where the type has none", () => {
    const empty: Record<Input["type"], unknown> = {
      text: "",
      textarea: "",
      code: "",
      select: "",
      number: null,
      quantity: null,
      duration: null,
      datetime: null,
      multiSelect: [],
      toggle: false,
      resourcePicker: null,
      namespacePicker: "",
      keyValue: {},
      stringList: [],
      file: null,
    };
    for (const [type, v] of Object.entries(empty)) {
      const i = input(type as Input["type"]);
      expect(toValue(i, toDraft(i, undefined)), type).toEqual(v);
      expect(isEmpty(i, toDraft(i, undefined)), type).toBe(type !== "toggle");
      expect(draftProblem(i, toDraft(i, undefined)), type).toBeUndefined();
    }
  });

  it("round-trips values", () => {
    const cases: [Input, unknown][] = [
      [input("number"), 0],
      [input("quantity"), "512Mi"],
      [input("datetime"), "2026-12-22T10:00:00Z"],
      [input("datetime"), "2026-12-22T10:00:42Z"],
      [input("datetime", {dateOnly: true}), "2026-12-22T00:00:00Z"],
      [input("keyValue"), {b: "1", a: ""}],
      [input("stringList"), ["b", "a", "b"]],
      [input("resourcePicker"), {gvr: "core.v1.pods", namespace: "a", name: "b"}],
      [input("resourcePicker", {multi: true}), [{gvr: "core.v1.pods", name: "b"}]],
      [input("namespacePicker", {multi: true}), ["a"]],
      [input("toggle"), true],
      [input("file"), "hello"],
    ];
    for (const [i, v] of cases) {
      expect(toValue(i, toDraft(i, v)), i.type).toEqual(v);
    }
  });

  it("text that does not read has no value and a message", () => {
    for (const [i, d] of [
      [input("number"), "5x"],
      [input("number"), "1,5"],
      [input("number"), "0x10"],
      [input("number"), "Infinity"],
      [input("quantity"), {n: "5", unit: "Zi"}],
      [input("duration"), "10"],
      [input("datetime"), {date: "2026-01-01", time: ""}],
      [input("datetime"), {date: "", time: "", bad: true}],
    ] as [Input, Draft][]) {
      expect(toValue(i, d), JSON.stringify(d)).toBeUndefined();
      expect(say(i, d), JSON.stringify(d)).toBeTruthy();
    }
  });

  it("numbers: whole, bounds, and past what a double holds", () => {
    const i = input("number", {integer: true, min: 0, max: 10});
    expect(say(i, "1.5")).toBe("Must be a whole number.");
    expect(say(i, "-1")).toBe("Must be at least 0.");
    expect(say(i, "11")).toBe("Must be at most 10.");
    expect(say(i, " 10 ")).toBeUndefined();
    expect(say(input("number"), "9007199254740993")).toBe("Too large.");
  });

  it("quantity and duration bounds compare values, not text", () => {
    const q = input("quantity", {unit: "bytes", min: "64Mi", max: "1Gi"});
    expect(say(q, {n: "1024", unit: "Mi"})).toBeUndefined();
    expect(say(q, {n: "1025", unit: "Mi"})).toBe("Must be at most 1Gi.");
    expect(say(q, {n: "63", unit: "Mi"})).toBe("Must be at least 64Mi.");
    expect(say(input("duration", {max: "1h"}), "61m")).toBe("Must be at most 1h.");
  });

  it("lengths count characters, not UTF-16 units", () => {
    const i = input("text", {minLength: 2, maxLength: 3});
    expect(say(i, "😀😀😀")).toBeUndefined();
    expect(say(i, "😀")).toBe("At least 2 characters.");
    expect(say(i, "abcd")).toBe("At most 3 characters.");
  });

  it("dates name what is missing", () => {
    const i = input("datetime");
    const d = (date: string, time: string): DatetimeDraft => ({date, time});
    expect(say(i, d("2026-01-01", ""))).toBe("Add the time.");
    expect(say(i, d("", "10:00"))).toBe("Add the date.");
    expect(say(input("datetime", {min: "2026-01-02T00:00:00Z", dateOnly: true}), d("2026-01-01", ""))).toMatch(
      /^Must not be before .*2026/,
    );
  });

  it("key-value rows: blank rows are nothing, a missing or repeated key is an error at its row", () => {
    const i = input("keyValue", {keyFormat: "labelKey", valueFormat: "labelValue", maxEntries: 2});
    const row = (id: number, key: string, value: string): PairDraft => ({id, key, value});
    expect(toValue(i, [row(1, "", ""), row(2, "a", "b")])).toEqual({a: "b"});
    expect(draftProblem(i, [row(1, "", "x")])).toEqual({message: "Add the key.", at: "1-key"});
    expect(draftProblem(i, [row(1, "a", "x"), row(2, "a", "y")])).toEqual({message: "The key “a” is there twice.", at: "2-key"});
    expect(draftProblem(i, [row(1, "a", "x y")])?.at).toBe("1-value");
    expect(say(i, [row(1, "a", ""), row(2, "b", ""), row(3, "c", "")])).toBe("At most 2 entries.");
    expect(toValue(i, [row(1, "__proto__", "x")])).toEqual(JSON.parse('{"__proto__":"x"}'));
  });

  it("a sensitive list never quotes an item", () => {
    const rows: ItemDraft[] = [{id: 1, value: "Hunter 2"}];
    expect(say(input("stringList", {itemFormat: "dns1123Label", sensitive: true}), rows)).not.toContain("Hunter");
  });

  it("a choice the options no longer have is named, unless custom values are allowed", () => {
    const options = [{value: "a"}, {value: "b"}];
    expect(draftProblem(input("select", {options}), "c")).toEqual({message: "“c” is no longer available. Choose again.", gone: true});
    expect(say(input("multiSelect", {options}), ["a", "c", "d"])).toBe("“c”, “d” are no longer available. Choose again.");
    expect(say(input("select", {options, allowCustom: true}), "c")).toBeUndefined();
    expect(say(input("multiSelect", {options, maxItems: 1}), ["a", "b"])).toBe("Choose at most 1.");
  });
});
