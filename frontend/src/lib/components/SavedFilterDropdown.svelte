<script lang="ts">
  import {preferencesStore, type SavedFilter} from "$lib/stores/preferences.svelte";
  import {savedFilterToQuery} from "$lib/search/serialize";
  import {Bookmark, X} from "lucide-svelte";
  import {
    SetClusterSavedFilters,
    SetSavedFilters,
    GetSavedFilters,
    GetClusterPrefs,
  } from "$api/github.com/Vilsol/klados/internal/services/configservice.js";
  import {SavedFilter as BindingSavedFilter} from "$api/github.com/Vilsol/klados/internal/config/models.js";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {serverMessage} from "$lib/utils/errors";

  type Scope = "cluster" | "global";

  let {
    gvr,
    contextName,
    currentQuery = "",
    onapply,
  }: {
    gvr: string;
    contextName: string;
    currentQuery: string;
    onapply?: (query: string) => void;
  } = $props();

  let dropdownOpen = $state(false);
  let showSaveForm = $state(false);
  let saveName = $state("");
  let saveScope = $state<Scope>("cluster");
  // The scope and name that the user was asked about.
  let taken = $state("");
  let confirmOverwrite = $derived(taken === `${saveScope} ${saveName.trim()}`);

  let savedFilters = $derived(preferencesStore.getSavedFilters(gvr));

  function toggleDropdown() {
    dropdownOpen = !dropdownOpen;
    if (!dropdownOpen) {
      showSaveForm = false;
    }
  }

  function applyFilter(filter: SavedFilter) {
    onapply?.(savedFilterToQuery(filter));
    dropdownOpen = false;
  }

  function openSaveForm() {
    showSaveForm = true;
    saveName = "";
    saveScope = "cluster";
    taken = "";
  }

  /** The filters of one scope alone: those of the preferences are of both. */
  async function filtersOf(scope: Scope): Promise<SavedFilter[]> {
    const filters = scope === "global" ? await GetSavedFilters(gvr) : (await GetClusterPrefs(contextName))?.savedFilters?.[gvr];
    return (filters ?? []) as SavedFilter[];
  }

  function store(scope: Scope, filters: SavedFilter[]): Promise<void> {
    const of = filters.map((f) => new BindingSavedFilter(f));
    return scope === "global" ? SetSavedFilters(gvr, of) : SetClusterSavedFilters(contextName, gvr, of);
  }

  async function saveFilter(force = false) {
    const name = saveName.trim();
    if (!name) {
      return;
    }
    try {
      const filters = await filtersOf(saveScope);
      const at = filters.findIndex((f) => f.name === name);
      if (at >= 0 && !force) {
        taken = `${saveScope} ${name}`;
        return;
      }
      filters.splice(at >= 0 ? at : filters.length, 1, {name, search: currentQuery.trim()});
      await store(saveScope, filters);
    } catch (e) {
      notificationStore.error("Failed to save the filter", serverMessage(e));
      return;
    }

    showSaveForm = false;
    dropdownOpen = false;
  }

  async function deleteFilter(index: number) {
    const {name} = savedFilters[index];
    try {
      // The list has those of all clusters first: a second one of the name is the cluster's.
      const all = await filtersOf("global");
      const first = savedFilters.findIndex((f) => f.name === name) === index;
      const scope = first && all.some((f) => f.name === name) ? "global" : "cluster";
      const filters = scope === "global" ? all : await filtersOf(scope);
      await store(scope, filters.filter((f) => f.name !== name));
    } catch (e) {
      notificationStore.error("Failed to delete the filter", serverMessage(e));
    }
  }

  function filterPreview(filter: SavedFilter): string {
    return savedFilterToQuery(filter) || "(empty)";
  }

  function handleClickOutside(e: MouseEvent) {
    const target = e.target as HTMLElement;
    if (!target.closest(".saved-filter-dropdown")) {
      dropdownOpen = false;
    }
  }
</script>

<svelte:window onclick={handleClickOutside} />

<div class="relative saved-filter-dropdown">
  <button
    type="button"
    class="p-1.5 rounded text-muted hover:text-fg hover:bg-surface-hover"
    title="Saved filters"
    onclick={toggleDropdown}
  >
    <Bookmark size={16} />
  </button>

  {#if dropdownOpen}
    <div class="absolute right-0 top-full mt-1 z-50 bg-surface border border-border rounded shadow-lg py-1 min-w-64">
      {#if !showSaveForm}
        <div class="px-3 py-1.5 text-xs font-medium text-muted uppercase tracking-wide">Saved Filters</div>

        {#if savedFilters.length === 0}
          <div class="px-3 py-2 text-sm text-muted">No saved filters for this resource</div>
        {/if}

        {#each savedFilters as filter, i}
          <div class="flex items-center hover:bg-surface-hover group">
            <button type="button" class="flex-1 text-left px-3 py-1.5" onclick={() => applyFilter(filter)}>
              <div class="text-sm text-fg font-medium">{filter.name}</div>
              <div class="text-xs text-muted font-mono truncate">{filterPreview(filter)}</div>
            </button>
            <button
              type="button"
              class="p-1 mr-2 rounded text-muted hover:text-destructive opacity-0 focus-visible:opacity-100 group-hover:opacity-100 transition-opacity"
              title="Delete filter"
              onclick={(e) => { e.stopPropagation(); deleteFilter(i) }}
            >
              <X size={14} />
            </button>
          </div>
        {/each}

        <div class="border-t border-border mt-1 pt-1">
          <button
            type="button"
            class="w-full text-left px-3 py-1.5 text-sm hover:bg-surface-hover disabled:opacity-50 disabled:cursor-not-allowed text-accent"
            disabled={!currentQuery.trim()}
            onclick={openSaveForm}
          >
            + Save current filter
          </button>
        </div>
      {:else}
        <div class="px-3 py-2">
          <div class="text-xs font-medium text-muted uppercase tracking-wide mb-2">Save Filter</div>

          <input
            bind:value={saveName}
            class="w-full px-2 py-1 text-sm bg-surface border border-border rounded text-fg placeholder:text-muted mb-2"
            placeholder="Filter name"
            onkeydown={(e) => e.key === 'Enter' && saveFilter()}
          >

          <div class="flex gap-3 mb-3 text-sm">
            <label class="flex items-center gap-1.5 text-fg">
              <input type="radio" bind:group={saveScope} value="cluster" class="accent-accent">
              This cluster
            </label>
            <label class="flex items-center gap-1.5 text-fg">
              <input type="radio" bind:group={saveScope} value="global" class="accent-accent">
              Global
            </label>
          </div>

          {#if confirmOverwrite}
            <div class="text-xs text-destructive mb-2">A filter named "{saveName.trim()}" already exists. Overwrite it?</div>
            <div class="flex justify-end gap-2">
              <button type="button" class="px-2 py-1 text-sm rounded text-muted hover:text-fg" onclick={() => { taken = "" }}>
                Cancel
              </button>
              <button
                type="button"
                class="px-2 py-1 text-sm rounded bg-destructive text-white hover:opacity-90"
                onclick={() => saveFilter(true)}
              >
                Overwrite
              </button>
            </div>
          {:else}
            <div class="flex justify-end gap-2">
              <button type="button" class="px-2 py-1 text-sm rounded text-muted hover:text-fg" onclick={() => (showSaveForm = false)}>
                Cancel
              </button>
              <button
                type="button"
                class="px-2 py-1 text-sm rounded bg-accent text-white hover:opacity-90 disabled:opacity-50"
                disabled={!saveName.trim()}
                onclick={() => saveFilter()}
              >
                Save
              </button>
            </div>
          {/if}
        </div>
      {/if}
    </div>
  {/if}
</div>
