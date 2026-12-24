import {beforeEach, describe, expect, it, vi} from "vitest";
import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";

const api = vi.hoisted(() => ({AddKubeconfigPath: vi.fn(), ImportKubeconfigContent: vi.fn(), BrowseKubeconfigFile: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice.js", () => api);

import KubeconfigImportDialog from "$lib/components/KubeconfigImportDialog.svelte";

describe("KubeconfigImportDialog", () => {
  beforeEach(() => vi.clearAllMocks());

  it("takes a file of any name, as most kubeconfigs are called config", async () => {
    api.ImportKubeconfigContent.mockResolvedValue([{}]);
    render(KubeconfigImportDialog, {props: {open: true, onsuccess: vi.fn()}});
    const input = document.querySelector("input[type=file]") as HTMLInputElement;
    expect(input.accept).toBe("");
    await fireEvent.change(input, {target: {files: [new File(["kind: Config"], "config")]}});
    await screen.findByText(/Selected: config/);
    await fireEvent.click(screen.getByRole("button", {name: "Import"}));
    await waitFor(() => expect(api.ImportKubeconfigContent).toHaveBeenCalledWith("kind: Config"));
  });
});
