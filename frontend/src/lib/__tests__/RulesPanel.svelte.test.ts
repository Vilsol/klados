import {render, screen} from "@testing-library/svelte";
import {describe, expect, it} from "vitest";
import RulesPanel from "$lib/components/panels/RulesPanel.svelte";

const cells = (rules: unknown[]) => {
  render(RulesPanel, {props: {obj: {rules}}});
  return screen.getAllByRole("row").slice(1).map((r) => [...r.querySelectorAll("td")].map((c) => c.textContent?.trim()));
};

describe("RulesPanel", () => {
  it("names the URLs of a rule that is about URLs, which are not resources", () => {
    expect(cells([{nonResourceURLs: ["/metrics", "/healthz/*"], verbs: ["get"]}, {nonResourceURLs: ["*"], verbs: ["*"]}])).toEqual([
      ["", "URLs: /metrics, /healthz/*", "get", ""],
      ["", "URLs: *", "*", ""],
    ]);
  });

  it("says * for the names of a rule that names no objects", () => {
    expect(cells([{apiGroups: [""], resources: ["pods"], verbs: ["get"]}])).toEqual([['""', "pods", "get", "*"]]);
  });
});
