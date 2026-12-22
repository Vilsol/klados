import {describe, expect, it} from "vitest";
import type {QuestionFacts} from "../host";
import {targetText} from "../question";

const facts = (over: Partial<QuestionFacts>): QuestionFacts => ({plugin: "p", cluster: "c", effect: "e", ...over});

describe("the host's side of a question", () => {
  it("says what it happens to", () => {
    const target = {kind: "Pod", namespace: "shop", name: "web"};
    expect(targetText(facts({target}))).toBe("Pod shop/web");
    expect(targetText(facts({target, count: 1}))).toBe("Pod shop/web");
    expect(targetText(facts({target, count: 1200}))).toBe("1,200 objects");
    expect(targetText(facts({}))).toBeUndefined();
  });
});
