import {describe, it, expect} from "vitest";
import {render, screen, fireEvent} from "@testing-library/svelte";
import KubeconfigIssues from "$lib/components/KubeconfigIssues.svelte";

const BUTTON = /2 kubeconfig problems/;

describe("KubeconfigIssues", () => {
  it("renders nothing without problems", () => {
    const {container} = render(KubeconfigIssues, {issues: {errors: []}});
    expect(container.textContent?.trim()).toBe("");
  });

  it("lists unreadable files and context errors", async () => {
    render(KubeconfigIssues, {
      issues: {
        errors: [
          {path: "/kube/bad.yaml", error: "/kube/bad.yaml: not a valid kubeconfig"},
          {path: "/kube/c.yaml", context: "dev", error: 'user "admin" is not defined in this file'},
        ],
      },
    });

    await fireEvent.click(screen.getByRole("button", {name: BUTTON}));

    expect(screen.getByText("/kube/bad.yaml")).toBeTruthy();
    expect(screen.getByText('Context "dev": user "admin" is not defined in this file')).toBeTruthy();
  });
});
