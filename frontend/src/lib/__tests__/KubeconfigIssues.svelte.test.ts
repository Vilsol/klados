import {describe, it, expect} from "vitest";
import {render, screen, fireEvent} from "@testing-library/svelte";
import KubeconfigIssues from "$lib/components/KubeconfigIssues.svelte";

const BUTTON = /2 kubeconfig problems/;

describe("KubeconfigIssues", () => {
  it("renders nothing without problems", () => {
    const {container} = render(KubeconfigIssues, {issues: {errors: [], shadowed: []}});
    expect(container.textContent?.trim()).toBe("");
  });

  // Every context is listed since contexts have ids: one with the name of an
  // earlier file's context is not hidden, and is not reported as hidden.
  it("lists unreadable files and context errors, and no context as hidden", async () => {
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
    expect(screen.queryByText(/hidden/)).toBeNull();
  });

  it("renders nothing when the only entries are same-named contexts", () => {
    const {container} = render(KubeconfigIssues, {
      issues: {errors: [], shadowed: [{name: "prod", sourcePath: "/kube/b.yaml", hiddenBy: "/kube/a.yaml"}]},
    });
    expect(container.textContent?.trim()).toBe("");
  });
});
