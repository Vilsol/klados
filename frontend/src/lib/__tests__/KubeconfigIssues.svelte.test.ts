import {describe, it, expect} from "vitest";
import {render, screen, fireEvent} from "@testing-library/svelte";
import KubeconfigIssues from "$lib/components/KubeconfigIssues.svelte";

const BUTTON = /3 kubeconfig problems/;
const HIDDEN = /Context "prod" in/;
const LOADED_FIRST = /is loaded first/;

describe("KubeconfigIssues", () => {
  it("renders nothing without problems", () => {
    const {container} = render(KubeconfigIssues, {issues: {errors: [], shadowed: []}});
    expect(container.textContent?.trim()).toBe("");
  });

  it("lists unreadable files and hidden contexts", async () => {
    render(KubeconfigIssues, {
      issues: {
        errors: [
          {path: "/kube/bad.yaml", error: "/kube/bad.yaml: not a valid kubeconfig"},
          {path: "/kube/c.yaml", context: "dev", error: 'user "admin" is not defined in this file'},
        ],
        shadowed: [{name: "prod", sourcePath: "/kube/b.yaml", hiddenBy: "/kube/a.yaml"}],
      },
    });

    await fireEvent.click(screen.getByRole("button", {name: BUTTON}));

    expect(screen.getByText("/kube/bad.yaml")).toBeTruthy();
    expect(screen.getByText('Context "dev": user "admin" is not defined in this file')).toBeTruthy();
    expect(screen.getByText(HIDDEN).textContent).toContain("/kube/b.yaml");
    expect(screen.getByText(LOADED_FIRST).textContent).toContain("/kube/a.yaml");
  });
});
