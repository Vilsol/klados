import {describe, it, expect} from "vitest";
import {answered, outcomeText, summary, type Outcome} from "$lib/utils/manifest";

const outcome = (object: number, more: Partial<Outcome>): Outcome => ({object, gvr: "core.v1.configmaps", kind: "ConfigMap", namespace: "default", name: `cm-${object}`, action: "", sent: false, ...more});
const size = {field: "data.size", manager: "hpa", from: '"5"', to: '"3"'};

describe("what the server says of a manifest", () => {
  it("tells what was applied from what would be", () => {
    expect(outcomeText(outcome(0, {sent: true, action: "created"}))).toBe("created");
    expect(outcomeText(outcome(0, {action: "created"}))).toBe("would be created");
    expect(outcomeText(outcome(0, {action: "unchanged"}))).toBe("would stay as it is");
    expect(outcomeText(outcome(0, {error: "no"}))).toBe("would fail: no");
    expect(outcomeText(outcome(0, {untried: "its namespace is made with it"}))).toBe("not tried: its namespace is made with it");
    expect(summary([outcome(0, {action: "created"}), outcome(1, {conflicts: [size]})])).toBe("Nothing was applied.");
    expect(summary([outcome(0, {sent: true, error: "no"})])).toBe("Nothing was applied.");
    expect(summary([outcome(0, {sent: true, error: "it may still take effect", unsure: true})])).toBe("1 uncertain.");
    expect(summary([outcome(0, {sent: true, action: "created"}), outcome(1, {sent: true, action: "unchanged"}), outcome(2, {sent: true, error: "no"}), outcome(3, {conflicts: [size]})])).toBe(
      "1 created, 1 unchanged, 1 failed, 1 not applied.",
    );
  });

  it("answers for what was asked about, keeps what was said before, and sends nothing twice", () => {
    const now = [
      outcome(0, {sent: true, action: "created"}),
      outcome(1, {conflicts: [size, {...size, manager: "keda"}], ticket: "t1"}),
      outcome(2, {conflicts: [{...size, field: "data.mode"}], ticket: "t2"}),
      outcome(3, {action: "configured"}),
      outcome(4, {action: "configured"}),
    ];
    const before = [{object: 2, left: ["data.size"]}, {object: 3, ticket: "t3"}];
    expect(answered(before, now, true)).toEqual([{object: 0, done: true}, {object: 1, ticket: "t1"}, {object: 2, left: ["data.size"], ticket: "t2"}, {object: 3, ticket: "t3"}, {object: 4}]);
    expect(answered(before, now, false)).toEqual([{object: 0, done: true}, {object: 1, left: ["data.size"]}, {object: 2, left: ["data.size", "data.mode"]}, {object: 3, ticket: "t3"}, {object: 4}]);
  });
});
