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

Each filter is a named preset combining any of: label selectors, annotation selectors, and a text search string. All fields are optional except `Name`.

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
`frontend/src/lib/search/serialize.ts` turns a filter into the text (`l:app=web`,
`ann:key=value`, then `search`) and back.

"Save current filter" asks for a name and for the scope, this cluster or all. Terms
that are neither a label nor an annotation with a value (`name:`, `namespace:`,
`column:`, what is negated) are kept in `search` as they were typed. The cross at a
filter deletes every filter of that name, in both scopes.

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
