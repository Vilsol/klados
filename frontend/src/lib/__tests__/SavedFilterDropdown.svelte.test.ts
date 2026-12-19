import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, fireEvent, waitFor} from "@testing-library/svelte";
import {Code, ConnectError} from "@connectrpc/connect";

const {GetClusterPrefs, SetClusterSavedFilters, GetSavedFilters, SetSavedFilters, notifyError} = vi.hoisted(() => ({
  GetClusterPrefs: vi.fn(),
  SetClusterSavedFilters: vi.fn(),
  GetSavedFilters: vi.fn(),
  SetSavedFilters: vi.fn(),
  notifyError: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetClusterPrefs,
  SetClusterSavedFilters,
  GetSavedFilters,
  SetSavedFilters,
  GetResolvedPrefs: vi.fn().mockResolvedValue(null),
}));
vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {error: notifyError, push: vi.fn(), success: vi.fn()},
}));

import SavedFilterDropdown from "$lib/components/SavedFilterDropdown.svelte";
import {preferencesStore} from "$lib/stores/preferences.svelte";

describe("SavedFilterDropdown", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    preferencesStore.prefs.savedFilters = {"core.v1.pods": [{name: "mine", search: "api"}]};
  });

  it("says so when deleting a filter of a context that is no longer loaded", async () => {
    GetSavedFilters.mockResolvedValue([]);
    GetClusterPrefs.mockRejectedValue(new ConnectError('context "kgone" is not loaded', Code.NotFound));

    render(SavedFilterDropdown, {props: {gvr: "core.v1.pods", contextName: "kgone", currentQuery: ""}});
    await fireEvent.click(screen.getByTitle("Saved filters"));
    await fireEvent.click(screen.getByTitle("Delete filter"));

    await waitFor(() => expect(notifyError).toHaveBeenCalledWith("Failed to delete the filter", "This cluster is no longer in your kubeconfig files"));
    expect(GetClusterPrefs).toHaveBeenCalledWith("kgone");
    expect(SetClusterSavedFilters).not.toHaveBeenCalled();
  });
});
