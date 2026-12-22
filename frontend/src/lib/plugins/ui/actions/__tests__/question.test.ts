import {describe, expect, it} from "vitest";
import type {QuestionFacts} from "../host";
import {questionTitle, questionVerb, targetText} from "../question";

const facts = (over: Partial<QuestionFacts>): QuestionFacts => ({plugin: "p", cluster: "c", effect: "e", ...over});

describe("the host's side of a question", () => {
  it("says what it happens to", () => {
    const target = {kind: "Pod", namespace: "shop", name: "web"};
    expect(targetText(facts({target}))).toBe("Pod shop/web");
    expect(targetText(facts({target, count: 1}))).toBe("Pod shop/web");
    expect(targetText(facts({target, count: 1200}))).toBe("1,200 objects");
    expect(targetText(facts({}))).toBeUndefined();
  });

  it("asks in klados' words, as the native client does", () => {
    const target = {kind: "Kustomization", namespace: "flux-system", name: "apps"};
    const asked = (over: Partial<QuestionFacts>) => [questionTitle(facts({target, ...over})), questionVerb(facts(over))];
    expect(asked({kind: "delete"})).toEqual(["Delete Kustomization flux-system/apps?", "Delete"]);
    expect(asked({kind: "patch"})).toEqual(["Change Kustomization flux-system/apps?", "Change"]);
    expect(asked({kind: "apply", creates: true})).toEqual(["Create Kustomization flux-system/apps?", "Create"]);
    expect(asked({kind: "command"})).toEqual(["Let the plugin p do this?", "Run"]);
    expect(asked({kind: "copy", target: undefined})).toEqual(["Let the plugin p do this?", "Continue"]);
  });
});
