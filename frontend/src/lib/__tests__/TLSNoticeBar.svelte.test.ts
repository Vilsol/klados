import {beforeEach, describe, expect, it, vi} from "vitest";
import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";

const api = vi.hoisted(() => ({
  DismissTLSNotice: vi.fn(),
  ListKubeconfigIssues: vi.fn(),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice.js", () => api);

import TLSNoticeBar from "$lib/components/TLSNoticeBar.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";

const text = "Klados still does not check the certificate of home.";

describe("TLSNoticeBar", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    clusterStore.kubeconfigIssues = {errors: []};
  });

  it("is not there without a notice", () => {
    render(TLSNoticeBar);
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("stays until it was read", async () => {
    clusterStore.kubeconfigIssues = {errors: [], tlsNotice: text};
    api.DismissTLSNotice.mockResolvedValue(undefined);
    api.ListKubeconfigIssues.mockResolvedValue({errors: []});
    render(TLSNoticeBar);
    expect(screen.getByRole("status").textContent).toContain(text);
    await fireEvent.click(screen.getByRole("button", {name: "Understood"}));
    expect(api.DismissTLSNotice).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(screen.queryByRole("status")).toBeNull());
  });
});
