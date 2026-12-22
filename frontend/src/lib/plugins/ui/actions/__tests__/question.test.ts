import {describe, expect, it} from "vitest";
import type {QuestionFacts} from "../host";
import {changeText, targetText} from "../question";

const facts = (over: Partial<QuestionFacts>): QuestionFacts => ({plugin: "p", cluster: "c", ...over});

describe("the host's side of a question", () => {
  it("says what kind of change it is", () => {
    expect(changeText(facts({change: "delete", propagation: "orphan"}))).toBe("Delete, what it owns stays");
    expect(changeText(facts({change: "delete"}))).toBe("Delete");
    expect(changeText(facts({change: "patch", subresource: "scale"}))).toBe("Change (its scale)");
    expect([undefined, true, false].map((exists) => changeText(facts({change: "apply", exists})))).toEqual(["Create or change", "Change", "Create"]);
    expect(changeText(facts({change: "command"}))).toBe("Run a command of the plugin");
    expect(changeText(facts({}))).toBeUndefined();
  });

  it("shows a change it has no words for rather than nothing", () => {
    expect(changeText(facts({change: "evict"}))).toBe("evict");
  });

  it("says what it happens to", () => {
    const target = {kind: "Pod", namespace: "shop", name: "web"};
    expect(targetText(facts({target}))).toBe("Pod shop/web");
    expect(targetText(facts({target, count: 1}))).toBe("Pod shop/web");
    expect(targetText(facts({target, count: 1200}))).toBe("1,200 objects");
    expect(targetText(facts({}))).toBeUndefined();
  });
});
