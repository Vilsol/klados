import {describe, it, expect, vi} from "vitest";
import {render, screen, fireEvent} from "@testing-library/svelte";
import {YAMLEditor} from "@klados/ui";

const cm = {kind: "ConfigMap", metadata: {name: "cm", resourceVersion: "1"}, data: {a: "1"}};

describe("YAMLEditor save refused by the host", () => {
  it("keeps editing open but disables Save with the reason, and never calls onSave", async () => {
    const onSave = vi.fn();
    render(YAMLEditor, {
      props: {obj: cm, ctxName: "ctx", gvr: "core.v1.configmaps", namespace: "default", name: "cm", onSave, saveDisabledReason: "This cluster is no longer in your kubeconfig files"},
    });

    await fireEvent.click(screen.getByText("Edit"));
    const save = screen.getByText("Save") as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    expect(save.title).toBe("This cluster is no longer in your kubeconfig files");
    expect(document.querySelector("[data-yaml-save-blocked]")?.textContent).toContain("This cluster is no longer in your kubeconfig files");

    await fireEvent.click(save);
    expect(onSave).not.toHaveBeenCalled();
  });

  it("saves when nothing refuses it", async () => {
    const onSave = vi.fn().mockResolvedValue(cm);
    render(YAMLEditor, {props: {obj: cm, ctxName: "ctx", gvr: "core.v1.configmaps", namespace: "default", name: "cm", onSave}});

    await fireEvent.click(screen.getByText("Edit"));
    expect(document.querySelector("[data-yaml-save-blocked]")).toBeNull();
    await fireEvent.click(screen.getByText("Save"));
    expect(onSave).toHaveBeenCalledOnce();
  });
});
