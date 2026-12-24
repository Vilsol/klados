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

  const pods = "core.v1.pods";
  const everywhere = {name: "erroring", search: "CrashLoop"};
  const ofCluster = {name: "prod-only", labels: {env: "prod"}};

  async function open(currentQuery = "") {
    preferencesStore.prefs.savedFilters = {[pods]: [everywhere, ofCluster]};
    GetSavedFilters.mockResolvedValue([everywhere]);
    GetClusterPrefs.mockResolvedValue({savedFilters: {[pods]: [ofCluster]}});
    render(SavedFilterDropdown, {props: {gvr: pods, contextName: "k1", currentQuery}});
    await fireEvent.click(screen.getByTitle("Saved filters"));
  }

  async function save(name: string, scope: string, query: string) {
    await open(query);
    await fireEvent.click(screen.getByText("+ Save current filter"));
    await fireEvent.input(screen.getByPlaceholderText("Filter name"), {target: {value: name}});
    await fireEvent.click(screen.getByLabelText(scope));
    await fireEvent.click(screen.getByText("Save"));
  }

  it("saves a filter of this cluster beside the cluster's own, without those of all clusters", async () => {
    await save("new", "This cluster", "web");
    await waitFor(() => expect(SetClusterSavedFilters).toHaveBeenCalledWith("k1", pods, [ofCluster, {name: "new", search: "web"}]));
    expect(SetSavedFilters).not.toHaveBeenCalled();
  });

  it("saves a filter of all clusters without those of this one", async () => {
    await save("new", "Global", "web");
    await waitFor(() => expect(SetSavedFilters).toHaveBeenCalledWith(pods, [everywhere, {name: "new", search: "web"}]));
    expect(SetClusterSavedFilters).not.toHaveBeenCalled();
  });

  it("keeps the query as it was typed", async () => {
    await save("new", "Global", ' l:app=a l:app=b "crash loop" ');
    await waitFor(() => expect(SetSavedFilters).toHaveBeenCalledWith(pods, [everywhere, {name: "new", search: 'l:app=a l:app=b "crash loop"'}]));
  });

  it("asks before it replaces a filter of the same scope, and leaves one of the other alone", async () => {
    await save("prod-only", "This cluster", "web");
    await fireEvent.click(await screen.findByText("Overwrite"));
    await waitFor(() => expect(SetClusterSavedFilters).toHaveBeenCalledWith("k1", pods, [{name: "prod-only", search: "web"}]));
  });

  it("saves a name that only the other scope has", async () => {
    await save("erroring", "This cluster", "web");
    await waitFor(() => expect(SetClusterSavedFilters).toHaveBeenCalledWith("k1", pods, [ofCluster, {name: "erroring", search: "web"}]));
    expect(SetSavedFilters).not.toHaveBeenCalled();
  });

  it("deletes the one that was pressed when both scopes have the name", async () => {
    await open();
    const twin = {name: "erroring", search: "web"};
    preferencesStore.prefs.savedFilters = {[pods]: [everywhere, twin]};
    GetClusterPrefs.mockResolvedValue({savedFilters: {[pods]: [twin]}});
    await waitFor(() => expect(screen.getAllByText("erroring")).toHaveLength(2));
    await fireEvent.click(screen.getAllByTitle("Delete filter")[1]);
    await waitFor(() => expect(SetClusterSavedFilters).toHaveBeenCalledWith("k1", pods, []));
    expect(SetSavedFilters).not.toHaveBeenCalled();
    await fireEvent.click(screen.getAllByTitle("Delete filter")[0]);
    await waitFor(() => expect(SetSavedFilters).toHaveBeenCalledWith(pods, []));
    expect(SetClusterSavedFilters).toHaveBeenCalledTimes(1);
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
