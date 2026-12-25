# Saved Filters — Implementation Reference

How saved filters are stored, resolved, and accessed.

## Data Model

```go
// internal/config/config.go
type SavedFilter struct {
    Name        string            `json:"name"`
    Labels      map[string]string `json:"labels,omitempty"`
    Annotations map[string]string `json:"annotations,omitempty"`
    Search      string            `json:"search,omitempty"`
}
```

Each filter is a named preset combining any of: label selectors, annotation selectors, and the text of the search box. All fields are optional except `Name`. What is saved from a list is in `search` alone, as it was typed; labels and annotations of their own come from the settings page, a hand edit and builds before 2026-12-24.

## Storage

Saved filters live in `config.json` at two levels:

```jsonc
{
  // Global filters — apply to any cluster
  "savedFilters": {
    "core.v1.pods": [
      { "name": "erroring", "labels": { "app": "web" }, "search": "CrashLoop" }
    ]
  },
  // Per-cluster filters — of one context, under its id
  "clusters": {
    "k3f2a91c04e": {
      "savedFilters": {
        "core.v1.pods": [
          { "name": "prod-only", "labels": { "env": "prod" } }
        ]
      }
    }
  }
}
```

The map key is the GVR string (e.g. `core.v1.pods`, `apps.v1.deployments`).

## Cascade Resolution

`ResolveForCluster(ctxName)` merges both levels: global filters come first, then per-cluster filters are **appended** (not replaced). For the example above, resolving for `k3f2a91c04e` yields 2 filters for `core.v1.pods`.

```go
// internal/config/resolve.go — relevant excerpt
for gvr, filters := range cluster.SavedFilters {
    r.SavedFilters[gvr] = append(r.SavedFilters[gvr], CloneSavedFilters(filters)...)
}
```

A filter that is saved alike for this cluster and for all clusters is two filters: the
list has both, and deleting one leaves the other.

Until 2026-12-24 the web app wrote the merged list into the scope that a filter was
saved for, so that `config.json` may have a filter twice from then. The first `config.Load`
of such a file drops what is in one list twice, and from a cluster's list what all
clusters have (`dropFilterCopies`); the file loses it with the next save, which also
writes `filterCopiesDropped`, so that this happens once. Filters that spread from one
cluster to all stay there: nothing tells them from those that were saved for all.

## Backend RPCs

| Method | Purpose |
|---|---|
| `ConfigService.GetSavedFilters(gvr)` | Read global filters for a specific GVR |
| `ConfigService.SetSavedFilters(gvr, filters)` | Write global filters for a GVR (empty array deletes the key) |
| `ConfigService.SetClusterSavedFilters(ctx, gvr, filters)` | Write per-cluster filters for a GVR |
| `ConfigService.GetResolvedPrefs(ctx)` | Returns `ResolvedPrefs` with merged `savedFilters` map |

All write methods trigger `config:updated` → preferencesStore auto-refreshes.

## Frontend Access

```typescript
// Preferred: use preferencesStore (already cascade-resolved)
import { preferencesStore } from '$lib/stores/preferences.svelte'

// Get all filters for the current cluster + GVR:
const filters = preferencesStore.getSavedFilters('core.v1.pods')
// Returns SavedFilter[] — global + per-cluster merged

// The interface:
interface SavedFilter {
  name: string
  labels?: Record<string, string>
  annotations?: Record<string, string>
  search?: string
}
```

`preferencesStore.prefs.savedFilters` is the full `Record<string, SavedFilter[]>` map. It re-fetches automatically when:
- The active cluster context changes (via `$effect` in `App.svelte`)
- Any config write occurs (via the `config:updated` event)

## In the list

The bookmark button in the toolbar of a list (`SavedFilterDropdown.svelte`) offers the
filters of the kind, each with its text. A click puts that text into the search, which
the user can then change: a filter is a preset and locks nothing.
`frontend/src/lib/search/serialize.ts` turns a filter into the text: `l:app=web`,
`ann:"note=two words"`, then `search`. The native client's `search.Saved` writes the
same, and `saved` in `testdata/search/cases.json` has what both must give.

"Save current filter" asks for a name and for the scope, this cluster or all, reads the
filters of that scope and writes them back with the new one. Both scopes may have a
filter of one name: the list shows the one of all clusters first, and the cross deletes
the one it is at.

## Settings UI

Filters are managed in `/settings/filters` (`FilterSettings.svelte`). It writes global filters with `ConfigService.SetSavedFilters()` and those of a cluster with `ConfigService.SetClusterSavedFilters()`.

## The native client

It offers what `config.json` has, and never writes that file. What the user saves
there is in `session-native.json`, by context (`""` for all) and GVR, with the
whole text in `search`:

```jsonc
{"filters": {"": {"core.v1.pods": [{"name": "erroring", "search": "label:app=web CrashLoop"}]}}}
```

`backend.Backend.Filters` gives both kinds, `internal/ui/shell/filters.go` has
the rules, and `internal/ui/search/saved.go` turns a filter into the text of the
filter box.
