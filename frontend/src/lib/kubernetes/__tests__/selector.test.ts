import {describe, expect, it} from "vitest";
import {selectsLabels} from "../selector";

const workload = (selector: unknown) => ({spec: {selector}});

describe("selectsLabels", () => {
  it.each([
    [{matchLabels: {app: "api"}}, true],
    [{matchLabels: {app: "web"}}, false],
    [{app: "api"}, true],
    [{app: "web"}, false],
    [{matchExpressions: [{key: "app", operator: "In", values: ["web", "api"]}]}, true],
    [{matchExpressions: [{key: "app", operator: "In", values: ["web"]}]}, false],
    [{matchLabels: {app: "api"}, matchExpressions: [{key: "tier", operator: "NotIn", values: ["test"]}]}, true],
    [{matchExpressions: [{key: "app", operator: "NotIn", values: ["api"]}]}, false],
    [{matchExpressions: [{key: "tier", operator: "Exists"}]}, false],
    [{matchExpressions: [{key: "tier", operator: "DoesNotExist"}]}, true],
    [{matchLabels: {}}, false],
    [undefined, false],
  ])("%j: %s", (selector, want) => {
    expect(selectsLabels(workload(selector), {app: "api"})).toBe(want);
  });
});
