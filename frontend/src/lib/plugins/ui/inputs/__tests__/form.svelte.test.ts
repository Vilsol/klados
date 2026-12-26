import {flushSync} from "svelte";
import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import type {Input} from "../../model";
import {type Field, type FormModel, FormState, TYPING_MS} from "../form.svelte";
import type {FormUpdate} from "../host";

const text = (id: string, more: Record<string, unknown> = {}): Input =>
  ({t: "input", k: `f:${id}`, id, type: "text", label: id, ...more}) as Input;
const model = (inputs: Input[], inputRev?: number, more: Partial<FormModel> = {}): FormModel => ({inputs, inputRev, ...more});
const get = (f: FormState, id: string): Field => {
  const x = f.fields.find((y) => y.id === id);
  if (!x) {
    throw new Error(`no field ${id}`);
  }
  return x;
};

/** The server of T27, as far as a form can tell: it keeps what it was sent and answers when told to. */
class FakeHost {
  sent: FormUpdate[] = [];
  send = (u: FormUpdate) => {
    this.sent.push(structuredClone(u));
  };
  get last(): FormUpdate {
    return this.sent.at(-1) as FormUpdate;
  }
}

describe("FormState", () => {
  let host: FakeHost;
  beforeEach(() => {
    vi.useFakeTimers();
    host = new FakeHost();
  });
  afterEach(() => {
    vi.useRealTimers();
  });
  const open = (m: FormModel) => new FormState(m, {id: "f", send: host.send});

  it("takes each value from the first model and never again", () => {
    const f = open(model([text("a", {value: "one"}), text("b", {value: "b"})], 0));
    get(f, "a").edit("typed", "typing");
    f.apply(model([text("a", {value: "two"}), text("b", {value: "changed underneath"})], 0));
    expect(get(f, "a").draft).toBe("typed");
    expect(get(f, "b").draft).toBe("b");
    expect(f.values()).toEqual({a: "typed", b: "b"});
  });

  it("sends an untouched value byte for byte as it came", () => {
    const f = open(
      model([text("q", {type: "quantity", value: "1e3"}), text("at", {type: "datetime", value: "2026-12-22T10:00:00.123+02:00"})]),
    );
    expect(f.values()).toEqual({q: "1e3", at: "2026-12-22T10:00:00.123+02:00"});
  });

  it("debounces typing, sends a choice at once with everything typed so far, and counts up", () => {
    const f = open(model([text("a"), text("t", {type: "toggle"})], 4));
    get(f, "a").edit("h", "typing");
    vi.advanceTimersByTime(TYPING_MS - 1);
    get(f, "a").edit("he", "typing");
    vi.advanceTimersByTime(TYPING_MS - 1);
    expect(host.sent).toEqual([]);
    vi.advanceTimersByTime(1);
    expect(host.sent).toEqual([{form: "f", rev: 5, values: {a: "he", t: false}}]);
    get(f, "a").edit("hey", "typing");
    get(f, "t").edit(true, "now");
    expect(host.last).toEqual({form: "f", rev: 6, values: {a: "hey", t: true}});
    vi.advanceTimersByTime(TYPING_MS * 2);
    expect(host.sent).toHaveLength(2);
  });

  it("ignores a late answer for older values, whatever it changes", () => {
    const f = open(model([text("scope"), text("ns")], 0));
    get(f, "scope").edit("all", "now");
    get(f, "scope").edit("ns", "now");
    f.apply(model([text("scope")], 1, {errors: ["old"]}));
    expect(f.fields.map((x) => x.id)).toEqual(["scope", "ns"]);
    expect(f.errors).toEqual([]);
    expect(f.settled).toBe(false);
    f.apply(model([text("scope"), text("ns", {error: "Pick one."})], 2));
    expect(f.settled).toBe(true);
    expect(get(f, "ns").problem?.message).toBe("Pick one.");
  });

  it("takes read-only from a late answer too", () => {
    const f = open(model([text("a")], 0));
    get(f, "a").edit("x", "now");
    f.apply(model([text("a")], 0, {readOnly: {reason: "Read-only mode is on for prod"}}));
    expect(f.readOnly?.reason).toBe("Read-only mode is on for prod");
  });

  it("a host that knows no revisions still updates the form", () => {
    const f = new FormState(model([text("a")]), {});
    get(f, "a").edit("x", "now");
    f.apply(model([text("a"), text("b")]));
    expect(f.fields).toHaveLength(2);
  });

  it("does not show the host's error on a value it has not judged", () => {
    const f = open(model([text("a")], 0));
    const a = get(f, "a");
    a.edit("bad", "now");
    a.edit("bad2", "typing");
    f.apply(model([text("a", {error: "bad is bad"})], 1));
    expect(a.problem).toBeUndefined();
    vi.advanceTimersByTime(TYPING_MS);
    f.apply(model([text("a", {error: "bad2 is bad"})], 2));
    expect(a.problem?.message).toBe("bad2 is bad");
    a.edit("good", "typing");
    expect(a.problem).toBeUndefined();
  });

  it("keeps the value of a field that is hidden, submits without it, and gives it back", () => {
    const f = open(model([text("a"), text("b")], 0));
    const b = get(f, "b");
    b.edit("mine", "now");
    f.apply(model([text("a")], 1));
    expect(f.fields.map((x) => x.id)).toEqual(["a"]);
    expect(f.shownValues()).toEqual({a: ""});
    expect(f.values()).toEqual({a: "", b: "mine"});
    f.apply(model([text("a"), text("b", {value: "default"})], 1));
    expect(get(f, "b")).toBe(b);
    expect(b.draft).toBe("mine");
  });

  it("keeps a choice that disappeared, says so at once, and takes it back when it returns", () => {
    const opts = (...v: string[]) => ({type: "select", options: v.map((value) => ({value}))});
    const f = open(model([text("s", {...opts("a", "b"), value: "b"})], 0));
    const s = get(f, "s");
    f.apply(model([text("s", opts("a"))], 0));
    expect(s.draft).toBe("b");
    expect(s.shown?.message).toBe("“b” is no longer available. Choose again.");
    f.apply(model([text("s", opts("a", "b"))], 0));
    expect(s.shown).toBeUndefined();
  });

  it("keeps the last options while new ones are pending, and judges nothing by them", () => {
    const f = open(model([text("s", {type: "select", options: [{value: "a"}], value: "a"})], 0));
    const s = get(f, "s");
    f.apply(model([text("s", {type: "select", state: "pending", disabled: true})], 0));
    expect(s.pending).toBe(true);
    expect(s.input.options).toEqual([{value: "a"}]);
    expect(s.disabled).toBe(true);
    f.apply(model([text("s", {type: "select", options: [{value: "b"}]})], 0));
    expect(s.pending).toBe(false);
    expect(s.problem?.gone).toBe(true);
  });

  it("a field that was pending from the start takes its value once it has one", () => {
    const f = open(model([text("a", {state: "pending"})], 0));
    expect(f.values()).toEqual({});
    expect(f.invalid().map((x) => x.id)).toEqual(["a"]);
    f.apply(model([text("a", {value: "v"})], 0));
    expect(get(f, "a").draft).toBe("v");
  });

  it("shows an error after the user leaves the field, or everywhere after a submit", () => {
    const f = open(model([text("a", {required: true}), text("b", {required: true, format: "dns1123Label"})], 0));
    const [a, b] = [get(f, "a"), get(f, "b")];
    b.edit("B", "typing");
    expect(b.shown).toBeUndefined();
    a.left();
    b.left();
    expect(a.shown).toBeUndefined();
    expect(b.shown?.message).toMatch(/lowercase/);
    expect(f.attempt().map((x) => x.id)).toEqual(["a", "b"]);
    expect(a.shown?.message).toBe("This field is required.");
    a.edit("x", "typing");
    expect(a.shown).toBeUndefined();
  });

  it("maps a refusal to its fields until they change; the rest is the form's", () => {
    const f = open(model([text("a"), text("b")], 0));
    f.refuse({message: "Refused.", fieldErrors: {a: "Taken.", nope: "Lost."}});
    expect(get(f, "a").shown?.message).toBe("Taken.");
    expect(f.errors).toEqual(["Refused.", "Lost."]);
    get(f, "a").edit("z", "typing");
    expect(get(f, "a").shown).toBeUndefined();
    f.attempt();
    expect(f.errors).toEqual([]);
  });

  it("sends the current values again when the server forgot them", () => {
    const f = open(model([text("a")], 0));
    f.resend();
    expect(host.sent).toEqual([]);
    get(f, "a").edit("x", "now");
    get(f, "a").edit("xy", "typing");
    f.resend();
    expect(host.last).toEqual({form: "f", rev: 2, values: {a: "xy"}});
    f.apply(model([], 0));
    expect(f.fields).toHaveLength(1);
  });

  it("survives values that are too large to send, and still takes the answers to earlier ones", () => {
    const send = vi.fn(() => {
      throw new RangeError("too large");
    });
    const f = new FormState(model([text("a")], 3), {send});
    get(f, "a").edit("x", "now");
    f.apply(model([text("a"), text("b")], 3));
    expect(f.fields).toHaveLength(2);
    expect(f.settled).toBe(false);
    expect(f.shownValues()).toEqual({a: "x", b: ""});
  });

  it("sends an unreadable number as null, and does not check a disabled field", () => {
    const f = open(model([text("n", {type: "number", integer: true})], 0));
    get(f, "n").edit("5x", "now");
    expect(host.last.values).toEqual({n: null});
    expect(f.invalid()).toHaveLength(1);
    f.apply(model([text("n", {type: "number", integer: true, disabled: true})], 1));
    expect(f.invalid()).toEqual([]);
  });

  it("an unknown type keeps the host's value", () => {
    const f = open(model([text("a", {type: "slider", value: {from: 1}})], 0));
    expect(f.values()).toEqual({a: {from: 1}});
    expect(f.invalid()).toEqual([]);
  });

  it("is dirty once the user changed something", () => {
    const f = open(model([text("a", {value: "v"})], 0));
    expect(f.dirty).toBe(false);
    get(f, "a").edit("w", "typing");
    expect(f.dirty).toBe(true);
  });

  it("forgets everything when it closes, sends nothing more, and never writes a value to the console", () => {
    const logs = (["log", "warn", "error", "debug", "info"] as const).map((m) => vi.spyOn(console, m));
    const f = open(model([text("token", {sensitive: true, minLength: 20, format: "dns1123Label"})], 0));
    const token = get(f, "token");
    token.edit("Hunter2", "typing");
    expect(f.attempt()[0]?.shown?.message).not.toContain("Hunter2");
    f.close();
    vi.advanceTimersByTime(TYPING_MS * 2);
    f.resend();
    expect(host.sent).toEqual([]);
    expect(token.draft).toBe("");
    expect(JSON.stringify(f.values())).not.toContain("Hunter2");
    for (const l of logs) {
      expect(l).not.toHaveBeenCalled();
      l.mockRestore();
    }
  });

  it("checks what is typed also when what drew it first is gone, as in a dialog that is drawn again", () => {
    const f = open({});
    $effect.root(() => void f.apply(model([text("a", {required: true})], 0)))();
    expect(get(f, "a").problem?.message).toBe("This field is required.");
    get(f, "a").edit("x", "typing");
    expect(get(f, "a").problem).toBeUndefined();
  });

  it("is reactive", () => {
    const f = open(model([text("a", {required: true})], 0));
    const seen: (string | undefined)[] = [];
    const stop = $effect.root(() => {
      $effect(() => {
        seen.push(get(f, "a").problem?.message);
      });
    });
    flushSync();
    get(f, "a").edit("x", "typing");
    flushSync();
    expect(seen).toEqual(["This field is required.", undefined]);
    stop();
  });
});
