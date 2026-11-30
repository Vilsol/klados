# Realtime list and watch redesign

Status: accepted (section 18). Tasks 1 to 6 are implemented: the Session protocol is normative in `proto/klados/v1/realtime.proto` (section 7.8 lists where it departs from the sketch below), and the server runs the real engine behind it (section 19, "Task 6 as built").
Date: 2026-11-29. Baseline: branch `audit/wave-3` (`c3758c4`, "Merge audit/phase-0: safety fixes and CI gate").

This document replaces how klados gets Kubernetes objects from the cluster onto the screen and keeps them current. It is written for someone who has not read the audit in `docs/audit/` (which is gitignored). Section 1 restates the problem; everything after it is the proposal.

Words used throughout:

| Term | Meaning |
|---|---|
| Source | Something that keeps a set of objects current: a client-go reflector against the API server, or a virtual producer (Helm releases, port-forwards). |
| Store | The server-side cache a Source fills: one compact Record per object. |
| Record | What the server keeps per object: identity, the computed column values ("cells"), and the stripped object bytes. |
| Projection | Turning an object into cells: Go enrichers, then CEL column expressions. |
| View | One client's query over a Store: kind, namespaces, filter, sort. It owns an ordered index of matching Records. |
| Window | The slice of a View the client can currently see (for example rows 4,800 to 5,000). |
| Session | One bidirectional Connect stream per browser window or pop-out, carrying every view, object watch and topic subscription of that window. |

---

## Contents

1. [The problem](#1-the-problem)
2. [Fixed decisions and goals](#2-fixed-decisions-and-goals)
3. [Scale: measurements and what breaks where](#3-scale-measurements-and-what-breaks-where)
4. [The new shape](#4-the-new-shape)
5. [Server-side cache](#5-server-side-cache)
6. [Columns, enrichers, filtering and sorting on the server](#6-columns-enrichers-filtering-and-sorting-on-the-server)
7. [The Session protocol](#7-the-session-protocol)
8. [Transport: connect-bidi-web or our own adapter](#8-transport-connect-bidi-web-or-our-own-adapter)
9. [Every other consumer of watch events](#9-every-other-consumer-of-watch-events)
10. [Frontend consequences](#10-frontend-consequences)
11. [Security and multi-client correctness](#11-security-and-multi-client-correctness)
12. [What gets deleted](#12-what-gets-deleted)
13. [Migration path](#13-migration-path)
14. [Testing](#14-testing)
15. [Limits of this design](#15-limits-of-this-design)
16. [Alternatives considered and rejected](#16-alternatives-considered-and-rejected)
17. [Risks and what I am least sure of](#17-risks-and-what-i-am-least-sure-of)
18. [Questions for the owner](#18-questions-for-the-owner)
19. [Implementation plan](#19-implementation-plan)
20. [Appendix: how the numbers were measured](#20-appendix-how-the-numbers-were-measured)
21. [Debug logging](#21-debug-logging)

---

## 1. The problem

### 1.1 How a list works today

```
ResourceListPage
  ResourceStore.start()
    Events.On("watch:{ctx}:{gvr}:{ns}")      -> transport shim adds topic, reopens one Subscribe server-stream
    ListResourcesWithVersion() unary RPC      -> whole list, every object, JSON
    StartWatch(rv) unary RPC                  -> WatchManager starts a hand-rolled watch loop (or no-op if one exists)
  WatchManager: Watch() loop, Go enrichers mutate each object, strip managedFields, Hub.Emit(topic, {type, object})
  Hub: per-subscriber queue, 75 ms coalescing window, Connect server-stream EventService.Subscribe
  wails-runtime.ts shim: one stream for all topics, swapped make-before-break when the topic set changes
  ResourceStore.applyPending(): rebuild a Map of all items, new array per batch
  ResourceList.svelte: filter, then evaluate the sort column's CEL per row, then TanStack Virtual
```

Files: `internal/watcher/manager.go`, `internal/server/hub.go`, `internal/server/events_handler.go`, `frontend/src/lib/transport/wails-runtime.ts`, `frontend/src/lib/stores/resource.svelte.ts`, `frontend/src/lib/components/ResourceList.svelte`.

### 1.2 Why updates arrive "sometimes, chaotically" and deleted pods linger

The audit found these defects. Each one is enough on its own to leave a deleted object on screen forever, because nothing ever sends another event for an object that is gone.

| Defect | Mechanism | Where |
|---|---|---|
| Topic-set change drops events | Changing which topics a window listens to swaps the stream; whatever the old subscriber held in its 75 ms coalescing buffer is discarded. Measured in Chromium: 810 of 3,599 events lost with a topic change every 300 ms. Opening the pod drawer, switching rows and navigating all change the topic set. | `wails-runtime.ts:71-112`, `hub.go:182-236` |
| List and watch are not ordered | The list and the watch are separate RPCs with no shared clock. If the watch for that key already runs (back-navigation within 30 s, Refresh, a second window), events newer than the list can arrive before the list response and get overwritten by it. A `DELETED` lost that way is lost for good. | `resource.svelte.ts:81-133`, `manager.go:125-131` |
| Reconnects never re-list | Any stream interruption (sleep, Wi-Fi change, overflow) silently resubscribes; nothing re-lists. The `:resync` signal is emitted once and lost if nobody is subscribed at that instant. | `wails-runtime.ts:104-109`, `manager.go:227-244` |
| Watches are not reference counted | One consumer's `StopWatch` tears the shared watch down 30 s later for everyone, including other windows. Closed tabs never stop theirs. | `manager.go:114-131`, `:312-339` |
| A throwing callback breaks the stream | One exception in any subscriber callback (including plugin code) tears down the shared stream and leaks a connection; five of them exhaust HTTP/1.1's six connections and hang the app. | `wails-runtime.ts:90-109` |
| Watch errors loop or go silent | Non-410 errors re-watch with zero backoff (86k to 129k `Watch()` calls in 500 ms measured); 403 or 404 retry every 5 s forever while the list looks live. | `manager.go:219-278` |

There are more (no heartbeat, unbounded byte sizes, Helm's snapshot bracket having no consumer, watches started with resource version `""` never reconciling deletes), but the table is the core. These are not independent bugs to patch one by one. They all come from the same split: the snapshot (a list RPC), the deltas (a pub/sub topic), the lifetime (two more RPCs) and the client's copy (a store in the webview) each have their own timing and nothing ties them together.

### 1.3 Why patching is not enough

Even with every defect fixed, two structural limits remain:

- **The webview holds every object.** Every list ships every full object as JSON to the webview, which keeps them in a Svelte `$state` array (deep-proxied), rebuilds a Map of all of them per event batch, and re-sorts all of them per batch when a sort is active. Section 3 shows that this stops being workable somewhere between 10k and 50k objects and is impossible at 100k.
- **Columns are computed per cell in the webview by cel-js**, while descriptors are validated by cel-go on the server. The two engines disagree: three built-in expressions already render blank under cel-js (`spec.names.shortNames.join(', ')`, `string(spec.attachRequired)`, `involvedObject.kind + '/' + involvedObject.name`), and every failure is swallowed into an empty cell (`frontend/src/lib/registry/index.ts:343-366`). Sorting by a CEL column means evaluating it for every row on every batch.

---

## 2. Fixed decisions and goals

Decided by the owner, not reopened here:

1. Redesign rather than patch.
2. Design for very large clusters; the webview cannot be where every object lives.
3. No Kubernetes Table API for lists. Columns stay CEL expressions over the object, fed by Go and Wasm enrichers, rendered by frontend renderers, all plugin-extensible.
4. The transport is a Connect bidirectional-streaming RPC defined in proto, carried over a WebSocket. No hand-rolled message protocol. Flow control is explicit because a WebSocket tells the server nothing about how fast the page is.
5. Desktop is the primary product; `klados serve` is experimental. Pop-out windows are separate clients of the same server, so multi-client correctness matters. The new transport sits behind `requireToken` and `loopbackOnly`.
6. Plugins run untrusted code and must not be able to stall or crash the list path.

Goals that follow from these:

- **Correct by construction.** A list on screen is always a state the server's cache actually had, never a merge of a list and some events. A reconnect is a fresh state, not a replay.
- **Constant webview cost.** The webview holds the visible rows plus overscan, regardless of cluster size.
- **One CEL engine.** cel-go on the server evaluates every list column, filter and sort key.
- **Bounded everything.** Memory per cache, bytes in flight per window, time per plugin call, queue length per consumer.
- **The ingest path never waits for a client or a plugin.** A slow window or a looping plugin cannot slow down how fast the server follows the cluster.
- **Health is visible.** Each list knows whether it is live, syncing, relisting, forbidden, unsupported or disconnected, and says so.

---

## 3. Scale: measurements and what breaks where

### 3.1 Measured numbers

All measurements use a synthetic but realistic Deployment pod: 2 containers, env vars, probes, a projected service-account volume, 5 conditions, 2 container statuses and 3 `managedFields` entries. It is 7.9 KB of JSON as the API server returns it (real pods range roughly 4 to 15 KB). Go 1.26, `k8s.io/apimachinery` v0.36.1, `cel-go` v0.27.0, 12-core Linux machine. Method and caveats are in the [appendix](#20-appendix-how-the-numbers-were-measured).

**Memory per pod in different forms** (Go heap after GC, 100,000 pods):

| Form | Bytes per pod | 10k pods | 100k pods |
|---|---:|---:|---:|
| Raw JSON as received | 8,216 | 82 MB | 822 MB |
| `unstructured.Unstructured`, full | 53,831 | 538 MB | 5.4 GB |
| `unstructured`, managedFields stripped, enriched (what today's watch emits) | 29,815 | 298 MB | 3.0 GB |
| Typed `corev1.Pod`, stripped | 10,899 | 109 MB | 1.1 GB |
| Stripped object as JSON bytes | 4,888 | 49 MB | 489 MB |
| Row record only (10 cells, labels, interned strings) | 878 | 9 MB | 88 MB |
| **Row record + stripped JSON bytes (proposed default)** | **5,766** | **58 MB** | **577 MB** |
| Row record + stripped JSON, deflate with a shared dictionary | 2,950 | 30 MB | 295 MB |

The map-of-maps form costs 6.8 times the JSON it came from. Holding `unstructured` objects in a server cache, the obvious first idea, needs 3 GB for 100k pods. That alone decides the Record format.

**CPU per pod:**

| Step | Time per pod |
|---|---:|
| Decode JSON into `unstructured` (one goroutine) | 68 µs (103 µs with a large retained heap) |
| Same, spread over 12 goroutines (effective) | 24 µs |
| Decode typed `corev1.Pod` from protobuf, for comparison | 8 µs |
| Strip `managedFields` | 0.5 µs |
| Marshal stripped object back to JSON | 48 µs |
| Pod enricher (equivalent of `PodEnricher`) | 17 µs |
| cel-go, all 10 pod columns, compiled programs | 3.1 to 3.9 µs |
| cel-go, one non-trivial expression (`filter`, map index) | 2.8 to 4.9 µs |
| Inflate one dictionary-compressed object | 47 µs |

**Operations over 100k rows:**

| Operation | Time |
|---|---:|
| Full sort by name (string, UID tie-break) | 49 to 64 ms |
| Full sort by restart count (int) | 35 to 54 ms |
| Full sort by node (low-cardinality string) | 44 to 86 ms |
| Move one changed row to its new sorted position | 8.5 µs |
| Filter scan: label equality and name substring | 25 ms |
| One window of 100 rows, 10 cells, as JSON | 20 KB |

**Today's path, for contrast:**

| Step | 10k pods | 50k pods | 100k pods |
|---|---:|---:|---:|
| Go: marshal the stripped list for `ListResources` | ~0.5 s (extrapolated) | ~2.7 s (extrapolated) | 5.4 s |
| Bytes sent to the webview | 49 MB (extrapolated) | 245 MB (extrapolated) | 490 MB |
| V8 `JSON.parse` of that list (Node 25, stand-in for the webview) | 132 ms | 877 ms | 2.55 s |
| V8 heap for the parsed list | 18 MB | 88 MB | 177 MB |
| Rebuild the keyed Map per event batch (today's `applyPending`) | 20 ms | 52 ms | 79 ms |

The V8 heap figures are optimistic: the synthetic pods all share one shape, which V8 stores compactly, and Svelte's deep `$state` proxies are not included. WebKitGTK (JavaScriptCore), the Linux desktop webview, was not measured.

### 3.2 What breaks at each size, today and after this design

| Objects of one kind | Today | This design |
|---|---|---|
| 1k | Works, apart from the correctness defects in section 1. | Trivial. |
| 10k | Each list is 49 MB of JSON and a 130 ms parse that blocks the main thread; each event batch costs 20 ms of Map rebuild plus a CEL re-sort, roughly 13 batches a second under churn. Usable but janky; the correctness defects get more likely as batches grow. | Server cache about 58 MB. Cold sync about 1 s and full re-sort 4 to 6 ms (both extrapolated from the 100k runs). Webview holds about 300 rows. |
| 100k | Not usable: 5.4 s to marshal, 490 MB over loopback, 2.5 s main-thread parse, 80 ms per batch. The hub's per-subscriber backlog (16,384 events) overflows during any rollout and the store silently goes stale. | Server cache about 577 MB (88 MB in rows-only mode). Cold sync 7 to 10 s, dominated by single-goroutine JSON decode and by moving ~790 MB from the API server; the UI shows progress and partial rows meanwhile. Full re-sort 35 to 65 ms, only on query change or very large bursts; ordinary changes cost 8.5 µs each. Webview unchanged. |
| 1M | Impossible. | At the edge. Rows-only mode about 0.9 GB plus 8 MB of index per open sort. The real limits move elsewhere: ~8 GB transferred from the API server per cold list, 70 to 100 s of decode, and a LIST that is itself a burden on the cluster. Supported only with explicit opt-in (section 15). |

### 3.3 Memory budget

Proposed defaults for the desktop build, all configurable:

- **Per-object cost estimate** = Record overhead + cells + stored object bytes. The Store tracks the sum exactly (lengths of byte slices plus a fixed per-cell estimate).
- **Global cache budget: 1 GiB** across all Stores of all clusters. 1 GiB holds roughly 180k pods in the default form, or 1.2M in rows-only form.
- When a new or growing Store would exceed the budget: first evict Stores that have no subscribers (least recently used first), then switch the largest Stores to **rows-only mode** (drop stored object bytes; the drawer and detail page fall back to `GetResource`; adding a new column then needs a relist, see section 6.3). If still over budget, refuse new Stores with a `RESOURCE_EXHAUSTED` view status that the list shows as "Too large to cache; narrow the namespace selection".
- Views add 8 bytes per matching row per sort index. Ten open sorted views over 100k rows is 8 MB.

---

## 4. The new shape

```
 Kubernetes API server
        |  LIST from the watch cache (resourceVersion 0), then WATCH from its resourceVersion with bookmarks
        v
 Source  (one per cluster x GVR x scope, shared by every window)
   client-go cache.Reflector  ->  ingest pipeline:
     decode (reflector goroutine) -> strip -> worker pool: Go enrichers, CEL cells, serialize
        v
 Store   (Records: identity + cells + stripped object bytes; Replace() diffs => deletes are never lost)
        |  non-blocking "these keys changed" notifications
        v
 View    (per query: namespaces, filter, sort -> ordered index of Records; facets; total count)
        |  coalescing tick (~50 ms) + byte credits from the client
        v
 Session (one Connect bidi stream per window, over WebSocket, behind requireToken + loopbackOnly)
        |  window state: ordered row ids + changed rows + total + status
        v
 Frontend ViewStore  ->  TanStack Virtual (count = total, rows fetched by window)
```

The main changes from today, and why:

1. **The server owns the snapshot.** A View is computed from the Store, and the Store is fed by a reflector that already serialises "list, then watch from that list's resource version" correctly. The frontend never lists and never starts a watch. The list/watch race cannot happen because there is only one copy of the data whose ordering matters.
2. **State, not events, goes to the client.** The server sends "this is what rows 4,800 to 5,000 look like now", not "pod X was modified". State can be coalesced (only the newest matters), resent after a reconnect, and dropped while the client is slow, with no correctness cost. Event streams can do none of these.
3. **Lifetime follows subscribers.** A Source runs while some View, object watch or internal consumer needs it, plus a grace period. Closing a window ends its Session, which releases its subscriptions. Nothing has to remember to call `StopWatch`.
4. **One stream per window, with in-band subscribe and acknowledge.** Adding a view or topic is a message on the existing stream. There is no stream swap and therefore no gap.
5. **Columns are computed once, on change, on the server.** Sorting and filtering use those precomputed cells.

---

## 5. Server-side cache

### 5.1 What watches the cluster

**Decision: client-go `cache.Reflector` (not a `SharedIndexInformer`), feeding a klados Store that implements `cache.ReflectorStore` and `cache.TransformingStore`.**

What the reflector gives us, verified in `k8s.io/client-go@v0.36.1/tools/cache/reflector.go`:

- **Streaming initial list (WatchList).** The `WatchListClient` client feature gate defaults to on from 1.35 (`features/known_features.go:141-144`). The reflector then opens a watch with `sendInitialEvents=true` and `resourceVersionMatch=NotOlderThan` (`reflector.go:851-857`), so a 100k-object collection arrives one object at a time instead of as one giant list response that would be decoded all at once. If the API server does not support it, the reflector falls back to a paginated list. The ListerWatcher has to be wrapped with `cache.ToListWatcherWithWatchListSemantics` (`listwatch.go:157`), otherwise the reflector disables WatchList (`reflector.go:361-367`). **Superseded after the real-cluster findings (section 18): WatchList is off by default and the initial snapshot is a list from the watch cache (section 5.5).**
- **The transform runs during the initial stream too.** In WatchList mode the reflector collects objects into a temporary store and applies our store's transformer to each one (`reflector.go:831-835`). The full `unstructured` object never accumulates; only our compact Record does.
- **Replace on (re)list.** After the initial sync and after every relist (including after `410 Gone`), the reflector calls `Store.Replace(allObjects, rv)`. Our Replace diffs against what it holds and removes every object that is no longer there. This is the fix for lingering pods: a delete missed for any reason is reconciled at the next relist.
- Bookmarks (`AllowWatchBookmarks: true`), randomised watch timeouts (minimum 5 minutes), resume from the last seen resource version, relist on 410 or "too large resource version", jittered exponential backoff (configurable through `ReflectorOptions.Backoff`).

Why not a `SharedIndexInformer`: its DeltaFIFO and per-handler processor queues duplicate what our Store and Views do, the per-handler buffers are unbounded, and the stored type must satisfy `meta.Accessor`. The raw reflector is the part we need. The cost: a raw `Reflector` has no public way to set a watch error handler (the field `watchErrorHandler` is unexported and only the informer sets it), so we observe errors by **wrapping the ListerWatcher**: our List and Watch functions see every 403, 404 and 410, and our wrapped `watch.Interface` sees every `watch.Error` event. That wrapper is where Source health (section 7.6) comes from. One detail: the temporary store in WatchList mode keys objects with `DeletionHandlingMetaNamespaceKeyFunc`, so the Record type must satisfy `metav1.ObjectMetaAccessor` (a small embedded `ObjectMeta` with name, namespace, UID and resource version is enough).

**Ingest pipeline.** The reflector decodes on one goroutine, and decode is the largest per-object cost (68 µs). Everything after decode is moved off that goroutine:

```
reflector goroutine: decode JSON -> transform(): strip managedFields etc., wrap as a pending Record
   -> bounded worker pool, sharded by object key (same key always on the same worker, so per-key order holds):
        Go enrichers -> CEL cells -> serialize stripped bytes -> commit to Store
   -> Store.Replace() waits for the pool to drain before diffing
```

At 100k pods this is about 7 s of serial decode plus about 0.6 s of parallel work, against roughly 6 s just to move 790 MB from the API server at 1 Gbit/s. When the pool's queue is full the transform blocks, which slows the reflector, which applies TCP backpressure to the API server. Memory during sync stays bounded.

**Arrival order is kept end to end (as built).** List items and watch frames are decoded on up to four goroutines, but each decoder hands objects on in the order they arrived (one result slot per item, consumed in order), so the Sink sees the server's order. The Store numbers every job as it is queued and its single committer applies jobs in that order whichever worker finishes first, so Records are committed, and reach listeners, in Sink order across objects, not only per object. A first load therefore appears in the order the server lists it (namespace, then name, for the API server). `Record.Version` is taken at commit, so sorting a `Store.Subscribe` snapshot by it gives commit order. Both rules are in the `Source` and `Sink` contracts and checked by the Stores suite ("commits follow the order of Sink calls") and `TestFirstLoadIsCommittedInArrivalOrder`.

**Progressive first paint.** Because the transform sees every object during the initial stream, the Store can publish "provisional" Records to Views while the Source is still `SYNCING`. The list fills in as data arrives and shows "Syncing 43,120 objects..." instead of a blank page for 10 s. The final Replace reconciles. This is optional for the first implementation.

**Later optimisation, not in scope:** typed protobuf decoding for the few hot built-in kinds (pods, events, nodes, replicasets) cuts decode from 68 µs to 8 µs per pod. CRDs stay JSON. This splits code paths, so it should wait until measurements on real clusters justify it.

**Virtual Sources.** Helm releases (`internal/helm/watch.go`) already produce snapshot-plus-delta; they become a Source that calls the same Store methods (`Replace` for a snapshot, `Upsert` and `Delete` for changes) instead of emitting `SYNC_START`/`SYNC_END` topics that nobody consumes. Port-forwards can become a virtual Source the same way (section 9).

### 5.2 Scope: what one Source covers

A Source is keyed by `(context, GVR, namespace or "*", field selector)`.

- **Single namespace selected:** one namespace-scoped Source.
- **All namespaces:** one cluster-wide Source.
- **Several namespaces selected:** if a cluster-wide Source for that GVR is already warm, use it with a namespace filter in the View. Otherwise, up to 5 selected namespaces get one namespace-scoped Source each, and the View merges them; more than that uses a cluster-wide Source. The threshold is a tunable.
- **Who decides:** the store side, in `Stores.AcquireScope` (task 3), from cached discovery and permissions (`realtime.ClusterInfo`) and the set of warm Stores; it returns a live `Coverage` that re-resolves after a 403 or a permissions change. Views never build Source keys. The exact policy is on `AcquireScope` in `internal/realtime/store.go` and is checked by `RunStoresConformance`; it also reuses a warm cluster-wide Store for a single namespace.
- **Kinds discovery does not know** resolve to no Stores and a Coverage status: `SYNCING` ("Waiting for API discovery") while `ClusterInfo.Discovered` is false, that is until the context's first discovery round has finished, or while the kind's group/version keeps failing discovery (an aggregated API that is down); `UNSUPPORTED` only once a finished round read that group/version without the kind (or for a context klados does not know at all, which nothing will discover). Each discovery round re-resolves them. Before, every first list showed "unsupported resource core.v1.pods" for the second or two discovery takes after connecting.
- **RBAC fallback:** if a cluster-wide list returns 403, the View falls back to namespace-scoped Sources for the namespaces the user may list (from the permissions klados already fetches, `cluster:{ctx}:permissions`) and reports status `PARTIAL`, for example "Showing 3 of 40 namespaces (no cluster-wide list permission)".
- **Cap without a cluster-wide list:** a scope that cannot switch to a cluster-wide Source uses at most `MaxNamespacedStores` (32) namespace-scoped Sources, whether the namespaces were selected or are all the user may list. Namespaces the permissions name are kept first, the rest in sorted order; the others are left out and the View reports `PARTIAL` ("Showing 32 of 40 selected namespaces (no cluster-wide list permission; at most 32 are listed one by one)"). Without the cap one query naming 5,000 namespaces started 5,000 API watches (review wave 7), because permissions klados fetches never name every namespace and so every selected one was tried. A user who may list cluster-wide never hits it: above 5 namespaces they get the one cluster-wide Source.
- **Field selectors** are for internal consumers only, never for user filters (user filters run on the server against the cache). Examples: events for one object (`involvedObject.uid=...`, already what `GetEvents` uses in `internal/services/resource.go:192`), a single object (`metadata.name=...`) for a deep-linked detail page, pods on one node (`spec.nodeName=...`).

### 5.3 What is kept per object, and what is stripped

A Record holds:

- Identity: UID, namespace, name, resource version (parsed to `uint64` for comparisons; the value stays opaque to everything except ordering of updates to the same object).
- Labels and annotations as maps of interned strings (needed for the label and annotation filters and for search facets).
- Owner reference UIDs (needed for the Related tab's owner index, section 9).
- Cells: one typed value per column in the GVR's current column set (section 6).
- Plugin enricher outputs: a small map per plugin (section 6.5).
- The stripped object as JSON bytes, unless the Store is in rows-only mode.

Stripped before storing:

- `metadata.managedFields` (often 30 to 40 percent of an object, never shown in lists).
- The `kubectl.kubernetes.io/last-applied-configuration` annotation (a full copy of the object).
- `data` and `stringData` values of Secrets (key names are kept). The list never shows values, and keeping every Secret of the cluster in process memory for no reason is a liability. `binaryData` of ConfigMaps.
- What counts as a Secret (or ConfigMap) is decided per object from its own `apiVersion` and `kind` as the API server sent them, or from the Store's parsed group and resource in any version, never from how the request spelled the GVR. Stores also accept only the spelling discovery uses (group, `core` for the empty group, version and resource, each in lowercase DNS syntax) and refuse any other with `INVALID_ARGUMENT`, because client-go lowercases the resource and path-joins the version: before this rule `core.v1.Secrets` and `core.v1/.secrets` reached `/api/v1/secrets` under Stores of their own, unstripped (review wave 7).

The stored bytes are the object **before** klados enrichers ran. Enricher outputs live in cells, not in the object. Export and the detail view therefore show the real object, not one with klados fields injected into `status` (today they do). Re-running the Go enrichers costs 17 µs per pod, so recomputing from the stored bytes is cheap.

The detail page's YAML editor still fetches the full object with `GetResource` (with managedFields, and a fresh resource version for conflict detection).

### 5.4 When caches start and stop

- A Source starts when the first subscriber needs it: a View, an object watch, or an internal consumer (plugin `k8s.watch`, the Related tab's child index).
- Each subscription holds a reference. Session end (window closed, crashed, socket dropped) releases every reference that Session held. There is no client-side "stop" call to forget.
- When the count reaches zero, a grace timer starts. Proposed: 2 minutes (today 30 s), so list, detail, back is free. If a subscriber returns within the grace period, the Source is reused with no API traffic.
- Idle Sources beyond the grace period are stopped. The memory budget can evict idle Sources earlier (least recently used).
- **Single-object Stores have no grace** (`metadata.name=` keys, the dedicated Stores of object watches): they stop when their last watch goes, so they number at most the open watches that need one (section 9.2).
- **Bounded warmth.** At most 64 unreferenced Stores stay warm at once (`store.DefaultMaxIdle`, `store.Config.MaxIdle`), and at most 16 unreferenced Views wait out their 30 s grace (`view.DefaultMaxIdle`); past either bound the one released longest ago stops at once. Only unreferenced ones count, so a client that churns watches or queries costs other windows at most their warm entries (a relist when they come back), never a Store or View they hold or a new one. Without this, 5,000 watch-then-release cycles holding one watch at a time left 5,000 live Stores and API watches for the full grace (review wave 7), and a View in its grace keeps its family's Coverage and therefore its Stores.
- On cluster disconnect, all Sources of that context stop and their Views report `DISCONNECTED`; rows stay on screen, dimmed. On reconnect, Sources restart and resume from their last resource version if the server still has it, otherwise they relist, and `Replace` reconciles.
- **As built:** each list-and-watch cycle of a reflector Source runs under a context that ends when the Connector's `Changed(context)` channel closes, which `cluster.RealtimeConnector` does on every connect, disconnect and health recovery. A kubeconfig change on disk (rotated credentials, a removed context) goes through `Manager.Disconnect` and `Connect`, so it ends the running list or watch at once; the next cycle asks the Connector again and gets `ErrDisconnected` (state `DISCONNECTED`, waiting for the next change) or an API built from the new `rest.Config`. Before, a running watch kept the old connection and its credentials, and the View stayed `LIVE`, until the API server ended the watch 5 to 10 minutes later (review wave 7). Virtual Sources built on the reflector (Helm releases) and the Wasm plugin `k8s.watch` get the same behaviour.
- Grace timers are compared by identity, not by "is a timer set" (the audit found a race in today's version, `manager.go:327-338`).

### 5.5 Load on the API server

- **One Source per key, shared by every window and consumer.** Today, distinct watches are already shared by key; the difference is that the list is now shared too. Ten windows on the same pod list cost one WATCH, not ten LISTs.
- **Initial sync (as built, after the real-cluster findings of section 18).** The first plan was WatchList. On a remote cluster a WatchList snapshot (`resourceVersion=""`, `NotOlderThan`) waited 6 to 11 s for the watch cache to prove it was fresh before the first byte, even for an empty kind, and watch responses are never gzip-compressed, so 678 pods (6 MB) took 14.7 s against 5.3 s for a plain list. Now, step by step:
  1. **LIST with `resourceVersion="0"` and `limit=500`** (client-go's reflector list, `reflector.go:674`). `"0"` means "any version": the API server answers from its watch cache at once, without the freshness wait. A cache-served `"0"` list ignores `limit` (still so in apiserver v0.36, `cacher.go` `computeListLimit`) and returns the whole collection in one response, which the server gzip-compresses above 128 KB. klados streams it: `RESTAPI.List` decodes the body item by item into the Sink (`TestAHugeListResponseIsDecodedInBoundedMemory`: a 312 MB body with a peak heap 5 MB above the start), so the size of the response never matters to memory. Gzip is negotiated by Go's transport (unless the kubeconfig sets `disable-compression`); with debug logging klados asks for it itself so `rt.source.page` can log `gzip` and `wire_bytes`.
  2. **A server that cannot serve from its cache** (watch cache disabled, or not yet initialised for this kind) answers the same request from etcd, in pages of 500 with `remainingItemCount` (`TestServerWithoutWatchCachePagesTheSnapshot`); the reflector follows the continue tokens and keeps paging later relists. A continue token that expires mid-list makes client-go's pager list again without a limit, which reopens the snapshot (`BeginReplace` restarts it).
  3. **Watch from the list's resourceVersion.** A cache answer may be a little stale (the cache lags etcd, or another API server of an HA control plane answered); the watch from that resourceVersion delivers everything since, so the Store catches up within the first events. If the snapshot is older than the watch history, the watch is refused with 410: that is a relist (`RELISTING`, not `ERROR`) from the last resourceVersion seen (not `"0"` again), and if that is too old as well client-go relists with `resourceVersion=""`, a consistent read (`TestExpiredSnapshotRelists`). Relists after a 410 or a connection change list at that resourceVersion with no limit (the reflector's own rule, to stay on the watch cache), streamed like the first.
  4. **WatchList is opt-in:** the config field `realtime.watchList` (read when the engine starts) sets `source.Options.WatchList`. It is still the better choice where a snapshot must be as fresh as etcd and consistent reads are fast; nothing turns it on by default.
  The old fallback described here before (retry with `resourceVersion=""` when the server ignores the limit) is not needed: streaming made the unpaginated response harmless.

  Reproduced with `klados serve --fake-cluster pods=780,configmaps=0,ttfb_ms=6000,bytes_per_s=750000` (780 pods of 7.6 KB, 6 MB, like the owner's 678 pods), from the `rt.load` lines: with WatchList (`realtime.watchList: true`, the old default) pods took 13,977 ms (TTFB 6,001 ms, 5,986,335 bytes uncompressed on the wire, first rows after 6,005 ms) and the empty kind 6,001 ms; with the cache list pods took 473 ms (TTFB 0.2 ms, 5,965,988 bytes in 354,027 gzip-compressed, first rows after 52 ms) and the empty kind 0.7 ms. On the owner's cluster the same two loads were 14,698 ms and 10,837 ms. 100k pods over loopback (`mise run load:realtime`, first line): cold sync 5.3 to 5.7 s against 5.6 to 6.2 s before (when the fake answered the same request in pages of 500), peak heap during the sync 1,326 to 1,343 MB above the start against 1,361 MB, heap per object 7,274 B against 7,275 B; one 760 MB response streams as cheaply as 200 pages. With `-gzip` (the fake compresses in the same process, so on loopback gzip is pure cost) 7.0 s.
- **Progress while syncing (`Status.Loaded`, `Status.Expected`).** While a snapshot is open, every status a Store publishes carries `Loaded`, the distinct objects the snapshot delivered so far (all committed when the status arrives), and `Expected`, the total when the server announced one (never below `Loaded`), else 0; both are 0 outside a snapshot. The Store sets `Loaded`; the Source reports `Expected`. The only cheap source of a total is `remainingItemCount`, which the API server sends on paginated lists: a server without a watch cache, or an etcd fallback, so there `Expected` is known from the first page. A cache-served list sends none, and klados does **not** make a second request for one: a `limit=1` list with `resourceVersion=""` is a consistent read, served from the watch cache since 1.31 after the same freshness wait that was measured at 6 to 11 s, so on exactly the servers where progress matters it would answer after the snapshot it was meant to describe, at the price of a request per Source and relist against the shared rate limit. `Expected` therefore stays 0 there, and the UI shows a count without a total.
- **Resource versions** are only ever handed back to the API server, never compared across objects in the client. The reflector manages them.
- **410 handling** is the reflector's relist, followed by our Replace diff. Today's frontend `:resync` dance disappears.
- **A broken watch connection is not a 410.** The watch decoder ends a stream that breaks, between frames or inside one (`io.ErrUnexpectedEOF`, a reset, a timeout), quietly, as client-go's `StreamWatcher` does, and the reflector resumes the watch from the last resourceVersion (bookmarks keep it fresh) with no LIST and no ERROR state. Only a frame that arrives whole and does not parse is an error that relists. Before, every network blip relisted every Source (about 5 s and 790 MB at 100k pods; review wave 7).
- **Client rate limits.** `internal/cluster/manager.go:321-350` builds the `rest.Config` without setting `QPS` or `Burst`, so client-go defaults apply: 5 QPS, burst 10 (`rest/config.go:47-48`). Opening a page that starts eight Sources plus the usual GETs gets throttled client-side. Proposal: QPS 50, burst 100 for the interactive connection. Long-running watches only pass the rate limiter when they are opened. API Priority and Fairness still protects the server.
- **Watches with errors that are not transient** (403, 404, method not supported) stop retrying and report a status. They retry only when the user asks or the cluster reconnects. No hot loops.

---

## 6. Columns, enrichers, filtering and sorting on the server

### 6.1 One CEL engine: cel-go

The Go side already validates descriptors with cel-go (`internal/resource/descriptor.go:94-104`). It now evaluates them too, and cel-js leaves the list path.

**Environment.** Today's cel-go environment declares only `metadata`, `spec` and `status`, and cel-js exposes `metadata`, `spec`, `status` and `type`. But built-in descriptors also use top-level fields such as `provisioner`, `handler`, `value`, `volumeBindingMode` and `involvedObject`. The new compiler parses each expression, collects its free identifiers, declares each as `dyn`, and at evaluation binds each identifier to the object's top-level field of that name. Existing descriptors keep working unchanged. Add `ext.Strings()` for `join`, `split` and similar.

I checked this approach in cel-go v0.27.0 against the three expressions that render blank today:

| Expression | cel-js today | cel-go with free-identifier binding and `ext.Strings()` |
|---|---|---|
| `spec.names.shortNames.join(', ')` | blank (`Unknown method: join`) | `po, pods` |
| `string(spec.attachRequired)` | blank | `true` |
| `involvedObject.kind + '/' + involvedObject.name` | blank (identifier not in context) | `Pod/web-1` |

A missing field is an evaluation error (`no such key`). It becomes a null cell, and the first failure per (column, error kind) is logged once, not swallowed silently.

**Untrusted expressions** (plugin and user columns) compile with `cel.CostLimit` and `cel.InterruptCheckFrequency`, so an expensive expression is cut off instead of stalling ingest. Expressions are compiled once per (GVR, expression) and cached.

**Plain dot paths** such as `metadata.name` (the majority) take a fast path that walks the map directly, like today's frontend does. In the benchmark, 10 compiled CEL programs per pod cost about the same as the fast path (3 to 4 µs versus 4 to 7 µs including row construction), so the fast path is a minor win, not a necessity.

### 6.2 Cells and sort keys

A cell is a typed value: null, string, int, double, bool, timestamp, or a small JSON value (for renderers that take structure, such as `containers` and `controlledBy`). Sorting compares typed values: numbers as numbers, timestamps as time, strings with a natural, case-insensitive comparison (so `web-2` sorts before `web-10`). The UID breaks ties, so the order is total and stable. Today's frontend sort converts everything to strings and guesses whether they are numbers (`ResourceList.svelte:249-266`).

Descriptor columns gain three optional fields:

- `id`: a stable identifier. Column preferences and views reference columns by id, not by display name. Defaults to the name for built-ins.
- `sortExpr`: sort by a different expression than the one displayed. "Ready 2/3" can sort by ratio; "Age" sorts by the timestamp it already holds.
- `inputs`: named extra expressions a renderer needs (section 6.6).

### 6.3 When cells are computed, cached and invalidated

- **On ingest**, for every object that is added or changed, the worker computes the cells for the GVR's **column set**: every column of the built-in descriptor (including hidden ones), plugin descriptor columns, and user-defined columns for that GVR. About 10 to 15 columns per kind at 3 to 6 µs per object; cheaper to compute them all than to track which window needs which.
- **Cells are invalidated only by a change to that object**, or by a change to the column set.
- **A new column at runtime** (a plugin loads, the user adds a custom column) bumps the column-set version and starts a **backfill**: decode the stored bytes, run the enrichers, evaluate the new column, using all cores. At 100k pods that is about 7 s of CPU, or under a second across 12 cores. Views show the column as "computing" until the backfill reaches them. In rows-only mode there are no stored bytes, so the Source relists instead.
- **Enrichers that depend on state outside the object** (the node enricher reads drain state, `internal/resource/enrichers/node.go:76`) declare that dependency. The owning service tells the Projector, which announces `Projector.OnReproject(context, gvr, keys)`; the Stores of that context and GVR re-run projection for those objects (task 2b moved this from a `Store.Reproject` nobody could reach; task 6 added the context, because drain state is per context and node, and `Project` takes it too). Today such changes show up only after the next unrelated update.

### 6.4 Go enrichers

They run in the worker, on the freshly decoded object that the worker owns, before CEL. Because nothing else holds that object, mutating it is safe. (With an informer, the stored object is shared and must not be mutated; the audit flagged this.) The `Enricher` interface stays as it is. The `EnricherRegistry` gets a lock or copy-on-write snapshot, because plugin reloads change it while workers read it (today it has no lock, `internal/resource/enricher.go`).

### 6.5 Wasm plugin enrichers: untrusted, so asynchronous

Today plugin enrichers run inline on every list and watch event, under one mutex per plugin, with no deadline (the audit reproduced a plugin hanging the whole process). In the new design they **never run on the ingest path**:

- **Built-in cells first.** A Record is committed and visible as soon as the Go enrichers and the built-in cells are done. Plugin cells start as "pending".
- **Per-plugin executor.** Each plugin instance gets one goroutine with a bounded queue. Queue entries are keys, not objects, and **latest wins**: an object that changes ten times while queued is enriched once, at its newest version. The executor reads the stored bytes when it picks up the key.
- **Deadlines and limits.** Each call gets a timeout (proposed: 50 ms per object, or a batch call `plugin_enrich_batch` with a deadline per batch), wazero `WithCloseOnContextDone(true)` so a looping guest is actually stopped, `WithMemoryLimitPages`, and a cap on result size.
- **Circuit breaker.** After N failures or timeouts in a window, the plugin's cells for that GVR become "unavailable", the plugin is marked degraded in the UI, and its queue is dropped. Retry happens on manual reload.
- **Output goes to its own namespace.** A plugin enricher returns a small object that is stored as `plugins.<pluginName>` on the Record, instead of being deep-merged into the Kubernetes object (today's merge logs a warning per overwritten field and turns integers into floats). Plugin CEL columns reference it as `plugins.certManager.expiresIn`; `plugins` is an extra CEL variable.
- **Re-entrancy is impossible by construction.** Host calls made from inside an enricher use non-enriching reads (`GetRaw`, `ListRaw`) and never call back into a guest.
- **Permission.** A plugin receives objects only for GVRs it holds `get` permission for. Today enricher GVRs need no resource permission at all.

Cost at scale: I did not measure Wasm call overhead. With JSON marshalling in and out it is probably 50 to 200 µs per object. Initial backfill for 100k pods would take 5 to 20 s of one core per plugin per GVR, running in the background while the list is already usable. A slow or trapping plugin delays its own cells, nothing else.

**As built (task 8).** `internal/plugin` (`wasm_runtime.go`, `enrichment.go`, `watch.go`, `objectstream.go`). Measured with an SDK-built standard Go reactor under wazero's compiler: about 0.2 ms per call for a tiny object and 1.1 to 1.2 ms for a 5 KB pod, nearly all of it the guest's JSON decoding, so the estimate above was 5 to 20 times low; a backfill of 100k 5 KB pods took 107 s for one plugin while the built-in cells were visible after 0.4 s. Decisions: the per-call deadline is 250 ms, not 50 ms, because host reads inside an enricher go to the API server; a timeout, trap or guest exit opens the breaker at once (the module's state is no longer trustworthy, and a timeout closes it), five oversized or malformed results within a minute do too; the executor serves the old list path's inline calls first and background keys after, so both paths share one goroutine per plugin; enrichment attaches through a `Stores` wrapper and outputs reach Records through a `Projector` wrapper and `OnReproject`, so `internal/realtime` did not change; plugin list columns are Projector columns with ids `<plugin>/<id>`. `plugin_enrich_batch` was not built: at these costs the fixed part per call is a fifth of the total.

### 6.6 Renderers, including plugin renderers

The webview no longer has full objects, so renderers receive **cell values**.

- Built-in renderers (`text`, `badge`, `age`, `progress`) take the cell value as they do now.
- `containers` today receives the whole pod (`ContainerSquares.svelte:52`). It becomes a JSON cell computed by the pod enricher (a compact list of per-container state, about 50 bytes per container).
- `controlledBy` becomes a JSON cell holding the controller owner reference (`{apiVersion, kind, name}`).
- **Plugin list column components** get `{value, inputs, ref, ctx}` instead of `resource`. `value` is the column's expression result, `inputs` are the column's declared extra expressions, `ref` is `{context, gvr, namespace, name, uid}`, `ctx` is the plugin context. A plugin that truly needs the whole object declares `needsObject: true`. The frontend then fetches full objects **for visible rows only** through `Session.FetchObjects(keys)`, served from the Store's bytes, cached by `uid@resourceVersion`, at most window-plus-overscan objects. This is a breaking change for plugin authors (question 2 in section 18).
- Overview fields and action `disabledWhen` in the drawer are evaluated server-side too and arrive with the single-object watch (section 9). With that, cel-js can be removed from the frontend entirely.

### 6.7 Filtering and search

- **Smart search terms** (free text, `name:`, `namespace:`, `label:`, `annotation:`, negation) are parsed in the frontend as today (`frontend/src/lib/search/parser.ts`) and sent as a structured `Filter` message. The server evaluates them against Record fields. Semantics stay the same as `frontend/src/lib/search/filter.ts`.
- **Saved filters** (labels, annotations, a search string; `docs/saved-filters.md`) map onto the same `Filter` message. Their storage does not change.
- **Optional CEL filter** (`where: status.restartCount > 5`), compiled with the cost limits above. Not required for the first version. It is a derived cell (`cel:<expression>`) the View requires from the Projector: computed at ingest and in one background backfill per new expression, never by decoding stored objects per query (that would be about 8.5 s of CPU per keystroke at 100k pods). A UI applies it on submit. An expression that does not compile is the view status `INVALID_QUERY`.
- **Multi-namespace selection** is part of the View's scope, not a client-side filter.
- **Autocomplete counts** (label keys and values, namespaces) currently scan all items in the webview (`frontend/src/lib/search/autocomplete.ts`). They become a `Facets` request on the View: the server counts over the View's scope, returning the top N.

### 6.8 Sorting and the ordered index

Each View keeps a slice of Record pointers sorted by `(sort key, UID)`.

- On a query change: filter and sort from scratch (35 to 86 ms at 100k).
- On Store changes, the View receives the changed keys and repositions each with two binary searches and a slice move (8.5 µs each at 100k). If a batch touches more than about 2 percent of the rows (a rollout storm), it re-sorts instead.
- Views with an identical normalised query share one index across Sessions. Two windows on the same list cost one index.
- **Provisional order while the first load runs** (step 1 after the real-cluster findings, section 18). Until the first load completes, a View orders by arrival instead of its sort: the Records it holds when it binds in commit order (`Record.Version`; a View created during a load therefore shows what the first one showed), then every Record it sees for the first time after all of them, in the order its Stores delivered them (interleaved as delivered when several per-namespace Stores feed it). A changing Record keeps its place; one that goes closes its gap. New rows therefore land only below what is already shown, whatever the sort. The load is complete when `realtime.LoadComplete` holds: the Coverage has Stores and no state of its own, every Store has loaded (`LIVE`, `POLLING`, `RELISTING`) or cannot load until something changes (`FORBIDDEN`, `UNSUPPORTED`, `TOO_LARGE`), and at least one has loaded; `SYNCING`, `ERROR` and `DISCONNECTED` Stores still load. Then the sort is applied once (one rebuild, `rt.view.rebuild cause=settle`), in the version that clears `WindowResult.Provisional`, and the View never goes back: relists, Coverage changes and Store restarts later move rows by the sort. A View over Stores that have all loaded (a second window, a new sort or filter on a warm list) is sorted from its first version; a sort or filter change during a load is its own View under the same rules. `Provisional` is false while the arrival order equals the sort (the default sort over one Store, whose objects arrive in namespace and name order), so that case shows no marker and is never re-sorted. In the implementation the arrival number of a row rides in its sort key, so the ordered index is unchanged; the family tracks whether arrivals still match the sort (a new row after a row that sorts after it, or a changed sort key, mark it out of order). The rule keys off Store states only, so a later metadata-first sweep (rows present, cells pending) can either keep its Stores out of `LoadComplete` or reuse the existing "sort cell pending sorts last" rule; nothing here assumes one sweep.

---

## 7. The Session protocol

### 7.1 One RPC

```proto
service RealtimeService {
  // One Session per browser window or pop-out. Carries views, object
  // watches and topic subscriptions. Ends when the window goes away.
  rpc Session(stream ClientMessage) returns (stream ServerMessage);
}
```

It is a normal Connect bidi RPC. In the browser it rides a WebSocket (section 8); Go tests call it over the in-process transport; the server does not serve it over plain HTTP (section 8.5). Unary RPCs (`GetResource`, `DeleteResource`, mutations, config) stay where they are, over fetch.

### 7.2 Messages (sketch)

```proto
message ClientMessage {
  oneof msg {
    Hello          hello          = 1;  // first message: protocol version, initial credit
    OpenView       open_view      = 2;
    UpdateView     update_view    = 3;  // any subset of scope/filter/sort/columns; bumps query_rev
    SetWindow      set_window     = 4;  // scrolling: offset, limit, anchor row
    CloseView      close_view     = 5;
    WatchObject    watch_object   = 6;  // one object: drawer, detail page, terminal
    Unwatch        unwatch        = 7;
    SubscribeTopics subscribe_topics = 8;  // small UI events (section 9)
    Unsubscribe    unsubscribe    = 9;
    ResolveKeys    resolve_keys   = 10; // select-all, bulk actions, copy names
    FetchObjects   fetch_objects  = 11; // full objects for visible rows (needsObject renderers)
    GetFacets      get_facets     = 12;
    Ack            ack            = 13; // flow control credit
    Pong           pong           = 14;
  }
}

message ServerMessage {
  uint64 seq = 1;                       // per Session, strictly increasing
  oneof msg {
    Welcome        welcome        = 2;  // session id, limits, heartbeat interval
    ViewStatus     view_status    = 3;
    WindowState    window_state   = 4;
    ObjectState    object_state   = 5;
    TopicEvents    topic_events   = 6;
    TopicOverflow  topic_overflow = 7;
    KeysPage       keys_page      = 8;
    ObjectsPage    objects_page   = 9;
    Facets         facets         = 10;
    SubError       sub_error      = 11; // a single subscription failed; the Session lives on
    Ping           ping           = 12;
  }
}

message OpenView {
  uint32 view_id = 1;                   // chosen by the client, unique per Session
  string context = 2;
  string gvr = 3;
  repeated string namespaces = 4;       // empty = all namespaces
  Filter filter = 5;
  Sort sort = 6;                        // column id + direction; UID always breaks ties
  repeated string column_ids = 7;       // the cells this client wants in rows
  Window window = 8;
  uint32 query_rev = 9;
}

message Window {
  uint32 offset = 1;
  uint32 limit = 2;                     // server caps at 500
  string anchor_uid = 3;                // optional: keep this row in place while data churns above it
}

message WindowState {
  uint32 view_id = 1;
  uint32 query_rev = 2;                 // client drops states for an older query
  uint64 view_version = 3;              // increases with every Store batch the View applied
  uint32 total = 4;                     // rows matching the query
  uint32 offset = 5;                    // may differ from the request when anchored
  repeated uint32 row_ids = 6;          // the window, in order
  repeated Row rows = 7;                // only rows that are new to the client or changed
  repeated uint32 forget_row_ids = 8;   // rows the client can drop from its row cache
}

message Row {
  uint32 row_id = 1;                    // Session-scoped handle for a UID
  string uid = 2;                       // sent once, when the row_id is first used
  string namespace = 3;
  string name = 4;
  uint64 version = 5;                   // Record version, to skip unchanged rows
  repeated Cell cells = 6;              // in column_ids order
}

message Cell {
  oneof v {
    string s = 1; int64 i = 2; double d = 3; bool b = 4;
    google.protobuf.Timestamp t = 5;
    bytes json = 6;                     // structured values for renderers
    CellState state = 7;                // PENDING | UNAVAILABLE | ERROR
  }
}

message ViewStatus {
  uint32 view_id = 1;
  enum State { SYNCING = 0; LIVE = 1; RELISTING = 2; PARTIAL = 3; FORBIDDEN = 4;
               UNSUPPORTED = 5; POLLING = 6; DISCONNECTED = 7; TOO_LARGE = 8; ERROR = 9; }
  State state = 2;
  string message = 3;                   // human-readable detail
  uint32 synced = 4;                    // objects received so far while SYNCING
  google.protobuf.Timestamp since = 5;
}

message Ack {
  uint64 processed_bytes = 1;           // cumulative bytes of ServerMessages the client has applied
}
```

Task 2 finalised the layout in `proto/klados/v1/realtime.proto`. The proto and its comments are normative; where they differ from this sketch the proto wins, and section 7.8 says what changed and why.

### 7.3 How the client says what it is looking at

- `OpenView` names the context, GVR, namespaces (empty for all, several for multi-select), filter, sort, the column ids it wants, and an initial window.
- `UpdateView` changes any of those and bumps `query_rev`. The server drops work for the old revision and the client ignores any `WindowState` carrying an older one. This avoids today's class of "late response overwrites newer state".
- `SetWindow` follows scrolling. It is cheap and is debounced to animation frames on the client.

### 7.4 How the server answers

- **State, not events.** Each `WindowState` describes the whole window: the ordered `row_ids`, plus the `rows` the client does not yet have in their current version. Applying a `WindowState` means "your window now looks exactly like this". Reapplying one is harmless and skipping an intermediate one is harmless. That is what makes coalescing and backpressure correct (section 7.5).
- **Row identity.** The server gives each UID a Session-scoped `row_id` (`uint32`) and sends the UID once. The ordered window then costs 4 bytes per row. Row identity is the UID, not namespace/name: a pod deleted and recreated under the same name is a new row. That is correct, and today's store, keyed by `namespace/name`, cannot tell the difference.
- **Stable ordering.** The order is a total order over `(sort key, UID)`, so two Records never swap places without a reason.
- **Stable scroll while data churns.** If the client is scrolled away from the top and passes `anchor_uid` (the top visible row), the server computes the anchor's new index and returns a window `offset` that keeps it in the same place on screen. The client adjusts `scrollTop` by `(new offset − requested offset) × row height`. Rows inserted above the viewport no longer push what you are reading down. At the top of the list the client sends no anchor, so new rows appear, unless a row is pinned (section 10.3): then the pinned row is the anchor wherever it is, also at the top. If the anchor row itself is deleted, the server anchors to its neighbour in the old order.
- **Counts.** `total` comes with every window. The header shows it instead of `filtered.length`.
- **Coalescing tick.** A View marks itself dirty when the Store reports changes in its scope. A per-Session tick (proposed 50 ms; adaptive, immediate after an idle period so a single change appears at once) recomputes each dirty window, compares row ids and row versions with what was last sent, and sends a `WindowState` only if something visible changed. Changes off-screen cost the client nothing except, possibly, a new `total`.
- **Sequence numbers.** Every `ServerMessage` carries `seq`. Within one WebSocket nothing can be lost or reordered, so a gap means a bug and the client resets the Session. `seq` is mainly what `Ack` accounting and debugging rely on.

### 7.5 Flow control

A browser WebSocket accepts data as fast as the network delivers it, whether or not the page keeps up, so the server learns nothing from TCP. The protocol therefore uses **byte credits**:

- `Hello` grants an initial credit, proposed 1 MiB. The server keeps `sent_bytes` and never lets `sent_bytes − processed_bytes` exceed the credit.
- The client sends `Ack{applied_seq}` (cumulative; task 2 replaced `processed_bytes`, see 7.8) **after it has applied messages to its stores, in a `requestAnimationFrame` callback**. If the main thread is busy, the acks are late and the server waits. If the window is hidden, browsers stop running animation frames, acks stop, and the server stops sending view data (measured under WebKitGTK in task 2: zero animation frames while hidden, see the appendix). A hidden pop-out costs nothing but heartbeats. When it becomes visible again, the server sends the current state of each window, not a backlog.
- While out of credit, the server keeps marking Views dirty but sends nothing. Because sync is state-based, nothing is queued and nothing is lost; when credit returns, each View sends one `WindowState` with its current state.
- Control messages (`Welcome`, `Ping`, `ViewStatus`, `SubError`, `TopicsSubscribed`, `TopicOverflow`) do not consume credit at all, so the client still learns about health while it is slow. (Task 2 replaced the proposed 64 KiB reserve: a hidden window never acks, so any finite reserve would eventually silence its heartbeats. Each control kind is bounded by rate or by the client's own requests instead.)
- Object watches behave the same way (latest state of the object).
- Topic events are the only real queue: bounded per Session by bytes (proposed 256 KiB). On overflow the server sends `TopicOverflow{sub_id}` once and drops further events for that subscription until the client re-subscribes. Topic consumers treat overflow and reconnects as "refetch" (section 9).
- **The cache never waits on a Session.** Stores notify Views by appending keys to a mutex-protected set; if that set grows past a threshold (about 5 percent of the View's rows), the View drops it and marks itself for a full recompute. Memory is bounded and the Store never blocks.

### 7.6 Heartbeats, health and reconnect

- **Heartbeats.** The server sends `Ping` every 15 s. The client answers with `Pong` from its message handler (not from a timer, because browsers throttle timers in background windows). The server ends a Session after 45 s without any client message. The client treats 45 s without any server message as a dead connection and reconnects. Timer throttling in hidden windows can stretch the client's detection to about a minute, which is acceptable.
- **Source health to the UI.** A Source's state comes from the wrapped ListerWatcher (section 5.1): `SYNCING` (with a progress count from the transform), `LIVE` once the first Replace has happened, `RELISTING` after a 410 or a reconnect until the next Replace, `FORBIDDEN` on 403, `UNSUPPORTED` on 404 or "method not supported" (CRD removed, API without watch), `POLLING` for list-only APIs (aggregated APIs such as `metrics.k8s.io`, listed every 30 s and diffed through Replace), `DISCONNECTED` when the cluster connection is down. A View over several Sources reports the worst state, and `PARTIAL` when some namespaces are forbidden. The list header shows a small status chip and dims rows when the state is not `LIVE`.
- **Session health to the UI.** The client's connection state (`connecting`, `live`, `reconnecting`, `failed`, `closed`) is observable (`RealtimeClient.onState`). All lists show "Reconnecting..." while it is not `live`.
- **Reconnect.** The client reconnects with jittered backoff (250 ms up to 5 s), sends `Hello`, then replays its current `OpenView`, `WatchObject` and `SubscribeTopics` messages with the same ids. The server answers with fresh `WindowState`s. There is no resume token and no replay of missed events, because nothing in the protocol depends on events. A server restart is handled the same way. A `401` (token cookie rejected) is not retried; the app shows an error asking to reopen the window. A browser hides the HTTP status of a failed WebSocket upgrade, so after a connect attempt that never reached `Welcome` the client probes `GET /healthz` with fetch and stops on 401.

### 7.7 Limits per Session

64 views, 256 object watches, 256 topics, 500 rows per window, 1 MiB per client message (set with `WithReadMaxBytes`; the library default is unbounded). Exceeding a limit fails that subscription with `SubError`; the Session continues.

### 7.8 Decisions made while writing the contract (task 2)

Writing the messages down exposed gaps in the sketch above. Each one is resolved in `proto/klados/v1/realtime.proto` (the comments there state the full contract); tasks 3 to 5 build against these answers.

- **Acks name a sequence number, not bytes.** `Ack{applied_seq}` acknowledges every message up to that `seq`. connect-es does not expose the size of a received message, and re-encoding each one to measure it costs what flow control is meant to save. The server remembers the size of each data message it sent and derives the bytes in flight from the acked `seq`. It sends a data message while `in_flight == 0 || in_flight + size <= credit`, so a single message larger than the credit still goes out once the client has caught up. `seq` increases by exactly one; a gap makes the client drop the Session and reconnect.
- **Two credit classes.** Data messages (`WindowState`, `ObjectState`, `TopicEvents`, `KeysPage`, `ObjectsPage`, `Facets`) consume credit. Control messages (`Welcome`, `Ping`, `ViewStatus`, `SubError`, `TopicsSubscribed`, `TopicOverflow`) never do. This replaces the 64 KiB reserve (see 7.5).
- **Topic subscriptions are acknowledged.** New server message `TopicsSubscribed{sub_id}`: every event published after it is delivered after it, so a consumer that refetches on subscribe does so after this message and cannot miss an event in between. `SubscribeTopics` on an existing `sub_id` replaces its topic set atomically and clears an overflow; during the swap an event on a topic in both sets can arrive twice, which hint payloads tolerate.
- **`UpdateView` replaces the whole query**, it does not patch it: a repeated field cannot say "unchanged", and an empty `namespaces` means all namespaces. Context and GVR may change too. The first `WindowState` of the new revision resends every row. The client drops `WindowState` and `ViewStatus` of older revisions centrally in `RealtimeClient`.
- **Row identity is per view.** A `row_id` is never 0 and never reused within its view (including across `UpdateView`); `Row.uid` is sent every time a row is sent, so no separate uid table exists. The client's row cache for a view is exactly the rows received for the current `query_rev` minus `forget_row_ids`; a newer `query_rev` replaces the cache. The server forgets every row that leaves the window, and a UID that comes back gets a fresh `row_id`.
- **Anchoring is made exact.** `Window` carries `anchor_uid` and `anchor_index` (the absolute index at which the client shows that row); the server returns `offset' = max(0, index(anchor) − (anchor_index − offset))` and keeps the anchor's position for later states until the next `SetWindow`. `WindowState.anchor_row_id` names the row actually used. The client computes its scroll correction from that row's displayed index before and after applying the state, never from offsets alone, so `SetWindow`s in flight cannot double-correct. If the anchor row is deleted, the nearest surviving neighbour from the last window sent becomes the anchor and keeps its own screen position (the rows above move down one to fill the gap). The Session passes the anchor and its neighbours to `View.Window` as a candidate list, so Views keep no anchor state.
- **Cell ids** name everything the server evaluates: `<column id>`, `<column id>:<input>` for a renderer input (section 6.6), `overview:<label>` for an overview field and `action:<name>` for a bool that is true when the action's `disabledWhen` holds. `ViewQuery.column_ids` and `WatchObject.cell_ids` use the same ids. An unknown id yields `CELL_STATE_UNAVAILABLE` cells, never an error, so a column whose plugin is unloaded degrades in place; sorting by it sorts every row last, which leaves UID order.
- **Sort order is fully specified.** Ties break on UID ascending (bytewise) in both directions. Ints and doubles compare numerically together, strings naturally and case-insensitively; kinds rank number < timestamp < string < bool < JSON; null and state cells sort after every value in both directions. No sort means namespace, then name, then UID.
- **Field selectors for internal consumers** ride in `ViewQuery.field_selector` (the events tab's `involvedObject.uid=<uid>`). The server allow-lists selector fields per GVR and refuses others with `INVALID_ARGUMENT`. User search never uses them.
- **The Related tab's query** is a filter term, `FIELD_OWNER_UID`, served from the owner index (section 9).
- **`SubError` has one meaning:** afterwards the server holds nothing for that (kind, id). A duplicate id closes the existing subscription too (the client is confused either way); closing an unknown id is a no-op; `UpdateView` or `SetWindow` on an unknown id fails with `NOT_FOUND`; a non-increasing `query_rev` fails the view with `INVALID_ARGUMENT`.
- **Requests** (`ResolveKeys`, `FetchObjects`, `GetFacets`) share a `request_id` space, answer in pages ending with `last`, and end with `FAILED_PRECONDITION` when their view changes query (silently when it closes). `ResolveKeys` must name the view's current `query_rev` and returns at most 100,000 keys in pages of 1,000. `FetchObjects` names `row_id`s (at most 1,000); ids the server has forgotten meanwhile come back `unavailable`, and objects are read when each 256 KiB page is sent, so a held request pins no old bytes. `GetFacets` counts over the view's scope, ignoring its filter. At most 16 requests are in flight. The client rejects pending requests when the Session ends and when their view closes or fails.
- **Object watches follow the name**; `ObjectState.uid` changes when the object is recreated. The stripped object is opt-in (`include_object`); cells come by cell id.
- **Session-level failures** end the RPC with a Connect code (listed on the RPC in the proto). The client gives up only on `failed_precondition` (protocol version: reload) and on a 401 from its `/healthz` probe; everything else reconnects with jittered backoff (250 ms doubling to 5 s, reset after a Session that reached `Welcome`).
- **Limits travel in `Welcome`.** `Window.limit` above 500 is clamped, not refused. The client checks a message's encoded size against `max_client_message_bytes` before sending it and throws instead of sending, so a replay after reconnect can never loop on an oversized message.
- **Enums have `UNSPECIFIED` zero values**, so a default `ViewStatus` is distinguishable from `SYNCING`. The file passes `buf lint` (STANDARD) except the request and response naming rule for the `ClientMessage`/`ServerMessage` pair, kept for readability.
- **Not in the proto yet, deliberately:** the capped object stream for frontend plugin `ctx.k8s.watch` (question 10 is open) and a `CancelRequest`. Both are additive and announced through `Welcome.features`.

**Revision after the contract review (task 2b,** `docs/audit/review-realtime-contract.md`**):**

- **Failures are statuses** unless the same request can never succeed. `Views.Acquire`, `Stores.AcquireScope` and `Objects.Watch` return errors only with `INVALID_ARGUMENT` (malformed GVR, field selector not allowed). Permissions, budget, unknown kinds and API errors are `ViewStatus` states; the view stays open with zero rows and recovers by itself (`FORBIDDEN` on a permissions refresh or reconnect, `TOO_LARGE` when the budget frees, `UNSUPPORTED` on a discovery change) or on `UpdateView`. A CEL filter that does not compile is the new state `SOURCE_STATE_INVALID_QUERY`, so a typing user never loses the view. `SubError` therefore needs no `query_rev`.
- **Derived cells.** `sort:<column id>` (the column's sortExpr, else its expr) and `cel:<expression>` are cell ids the server derives. Sorting always uses the `sort:` cell. While a derived cell is pending the row does not match the filter, sorts last, and the view reports `SYNCING`.
- **What is computed at ingest (second review, N3):** every descriptor, plugin and user column of a GVR and its `sort:` cell, which is an alias of the column's own cell (`NewAliasedColumnSet`) when there is no sortExpr. A click on a column header is therefore one re-sort of precomputed keys, never a backfill. On demand, through `Projector.Require` and one backfill each: `cel:` filters (user-typed, applied on submit) and descriptor ids nothing displays (`overview:`, `action:`, unused inputs) while an object watch needs them.
- **`Require` accepts any cell id (N1):** ids already in the set change nothing, computable ones are added and reference counted, ids the Projector cannot compute are left out without error (their cells are `UNAVAILABLE`), and only a `cel:` id that does not compile is an error. `Objects.Watch` never fails because of the client's `cell_ids`. `OnColumnsChanged` runs only after `Columns(gvr)` returns the new set (N2).
- **Column-set protocol.** A Store never commits a Record computed against an older `ColumnSet` than the newest it has observed (the single committer reprojects it), backfills Records that lack an id of the current set, and may stop early when the set shrinks. `Project` evaluates any set it handed out; ids it can no longer evaluate are `UNAVAILABLE`.
- **Concurrency rules** are the package comment of `internal/realtime/api.go`: callbacks run outside the publisher's locks, one at a time in publish order, may read the publisher and cancel themselves, and take only private short locks (a View queues Store changes for its own goroutine, so a re-sort never delays ingest); a delivery that began before `cancel` returned may still call the callback once, and none that begins later does (second review, N4: the stronger promise cannot be kept without waiting, which self-cancel forbids); the ctx of `Acquire`-style calls carries the logger only; each Store has one committer.
- **Streamed snapshots.** `Sink` is `BeginReplace`, `Upsert`..., `EndReplace(rv)`: no Source ever holds a whole list. `Upsert` may block (backpressure), drops objects without a UID, replaces a different live UID with the same name, and keeps the Record of an unchanged resourceVersion.
- **`Record.Version` is process-wide** (`realtime.NextVersion`), so `uid@version` caches survive Store eviction and Stores overlapping.
- **`View.Version` and `Subscribe` fire only when the result changes**, not on batches that touch no matching Record.
- **Unknown client messages are ignored** (logged once), and `Welcome.features` lists additive capabilities.
- **Topic overflow heals itself:** the client re-subscribes on the next animation frame and consumers refetch on `subscribed`, never before.
- **Anchor fallback is nearest-first** (next, previous, second next, ...). A view that exhausts its `uint32` row ids is closed with `RESOURCE_EXHAUSTED` and reopened by the client. Progress-only `ViewStatus` goes out at most once a second.
- **Session fairness:** the data class that flushes first rotates, so a busy view cannot starve watches, topics and requests; a Session out of credit does no window work at all.

**Step 1, loading (after the real-cluster findings, section 18; additive, older clients and servers ignore the new fields):**

- **`WindowState.provisional_order`** (field 10) says the rows are in arrival order because the view's first load still runs (section 6.8). It is on the window, not the status, so the state that applies the sort is the state that clears it. A flip alone is a visible change: the Session sends a WindowState for it even when no row changed.
- **`ViewStatus.loaded` and `expected`** (fields 7, 8) carry `realtime.Status.Loaded` and `Expected` summed over the view's Stores (`realtime.LoadProgress`; `expected` 0 when any Store still loading does not know its size, which is the usual case: only paged lists announce a total). A Store reports no progress once its snapshot closed, so a View remembers each Store's last progress (`realtime.KeepProgress`) and counts a loaded Store as complete at that size while others still load. They count objects of the Sources, not rows the filter matches, and are rate-limited like `synced`.
- **Object watches on a loading list (section 9.2):** `ObjectState.fidelity` (field 11, enum `ObjectFidelity`: `NONE` rows-only, `METADATA` metadata-only Stores, `FULL` the stored object; `UNSPECIFIED` from older servers, read as `FULL` when bytes are set) and `redacted_fields` (field 12: top-level fields whose values the cache blanks, keys kept; Secret `data` and `stringData`, ConfigMap `binaryData`). `state` `SYNCING` with `exists` set means the object came from a list whose first load still runs. Go side: `Objects.Watch` takes the fidelity the client needs, `Stores.AcquireExisting` takes a reference only to a Store that exists, in any state.
- **Statuses never overtake their rows.** A View reports each Store's status in the order the Store delivered it with its batches (`StoreListener.OnStatus`), never by polling `Store.Status`, so a Live View holds the rows that made its Stores Live. The Session sends `LIVE`, `PARTIAL` and `POLLING` only after a WindowState it computed after reading the status, in the same flush; while the client is out of credit such a status waits with the data, and every other state still goes out at once. A client therefore never sees LIVE with the rows of an earlier moment, and the first window of a view with no rows yet is not mistaken for an empty list (the client additionally draws "empty" only for a live view, section 10.3).

The Go contracts behind the Session are in `internal/realtime/` (`api.go` holds the package rules, `store.go` the store side, `view.go` the projection side, `objects.go` object watches and topics, `order.go` the normative `CompareRecords`, `CompareNatural` and `FilterTerm.Matches`). `Source` writes into a Store through a streaming `Sink`; `Stores` hands out shared Stores, resolves list scopes into a live `Coverage`, and offers `Lookup` of warm Stores; a `Store` publishes immutable `*Record`s and notifies `StoreListener`s per committed batch; the `Projector` computes cells, owns the column sets and announces changes and reprojections; `Views` shares one `View` per normalised query and a `View` answers windows, keys and facets from one version; `Objects` serves single-object watches from the Store covering the object, also while it loads, and from a single-object Store only by the rules of section 9.2. `Backend` bundles `Views`, `Objects` and `Topics` for the Session; a nil member makes the Session refuse that kind with `UNIMPLEMENTED`, which is how the app runs today. `internal/realtime/realtimetest` holds the fakes, reference implementations and conformance suites (section 19).

---

## 8. Transport: connect-bidi-web or our own adapter

### 8.1 What connect-bidi-web is

I cloned the repository (github.com/sudorandom/connect-bidi-web) and read its Go and TypeScript sources; what follows is from that reading and from building it.

- **Licence:** Apache-2.0, with a NOTICE that credits code derived from connect-go and connect-es. Fine to depend on or vendor.
- **Maturity and maintenance:** first commit 2026-08-05, last commit 2026-08-11, 52 commits, one author. The npm packages are at 0.3.0 (published 2026-08-07); no release or commit since. The author's commit email is at buf.build, but the README says "Not an official ConnectRPC project". As of this writing it has been dormant for three and a half months.
- **Go side:** `connectwebsocket.NewHandler(*connect.Server)` is an `http.Handler`. It requires **connect-go v2**: it pins a pseudo-version of the v2 branch from 2026-08-01. connect-go v2.0.0 was released on 2026-10-07 (v2.0.2 on 2026-10-21). I rebuilt the library against v2.0.2: it compiles, and its Go tests, including the end-to-end tests, pass. It uses `github.com/coder/websocket` v1.8.15 (klados already has coder/websocket as an indirect dependency; logs and exec use gorilla).
- **TypeScript side:** `@sudorandom/connect-bidi-web` has peer dependencies `@connectrpc/connect ^2.1.0` and `@bufbuild/protobuf ^2.7.0`. This repo resolves 2.1.2 and 2.12.1, so it is compatible. ESM only, fine for Vite. It provides `createConnectWebSocketTransport` and a composite transport that sends unary calls over fetch and streams over the WebSocket. It builds on `@connectrpc/connect/protocol` helpers, which couples it to connect-es internals across minor versions. The WebSocket URL is hard-coded to `/websocket` under `baseUrl`.
- **Multiplexing:** one WebSocket per transport, any number of RPCs, each frame prefixed with a 4-byte stream id. A headers frame (`0x06`) opens a stream and carries `:path` and metadata, end-stream (`0x02`) half-closes, reset (`0x07`) cancels one stream. A per-stream-connection option exists.
- **Keepalive:** none on the Go side; no WebSocket ping, no idle timeout. Version 0.3.0 added idle timeouts only to the TypeScript server adapters (Node, Cloudflare). The browser client has none.
- **Backpressure:** none, as the README says: "There is no per-stream flow control". Server to client, writes block on TCP, but the browser reads eagerly and the client enqueues into a `ReadableStream` without checking `desiredSize`. Client to server, `socket.send` ignores `bufferedAmount`. On the server, each stream has a 64-envelope inbox, and the shared read loop blocks when one is full (head-of-line blocking for the connection's other streams).
- **Limits:** the server calls `conn.SetReadLimit(-1)` and `ReadMaxBytes` defaults to 0 (unbounded). We must pass `WithReadMaxBytes`.
- **Origin:** `coder/websocket`'s `Accept` checks that Origin matches Host by default; `WithAcceptOptions` adds the Vite dev origin.
- **Interceptors:** the handler dispatches through `(*connect.Server).Call`, so connect-go v2 interceptors registered on the server apply (from reading the code; not tested).

### 8.2 Why an "own thin adapter" also means connect-go v2

connect-go v1 (which klados used, v1.20.0, until task 1 moved it to v2.0.2) cannot serve a bidi RPC over anything but HTTP/2: `handler.go:265` rejects bidi when `request.ProtoMajor < 2`, and v1 has no public way to dispatch an RPC into a handler with a custom stream. connect-go v2 adds exactly that: `(*connect.Server).Call(ctx, procedure, callInfo, stream)` (`connect.go:344` in v2.0.2). Any clean WebSocket adapter, ours or this library, sits on that API. On v1 an adapter would have to fake an HTTP/2 request with a piped body and a flushing response writer: fragile, and against "stay within Connect".

So the v2 migration is a precondition either way. I ran the official migration tool (`connect-go-v2-migrate` v1.0.0) in dry-run mode on a copy of this repo: 15 files get automatic rewrites (all in `internal/server/`), 1 item needs a manual change (the `EventService.Subscribe` stream parameter, code this design deletes anyway), and 2 files need a second pass after regenerating stubs. The migration guide says v1 stays supported and that v1 and v2 can coexist in one module, so the move can be one mechanical commit. One open item: the Nix build takes `protoc-gen-connect-go` from nixpkgs (`flake.nix:43`), and I did not check whether nixpkgs has a v2 build. If not, the flake has to build the plugin from source. (Task 1: the locked nixpkgs has only v1.19.1, so `flake.nix` builds v2.0.2 from source.)

### 8.3 Cost of each option

| | Depend on connect-bidi-web | Write our own adapter |
|---|---|---|
| Code we own | A seam file on each side (about 50 lines each) | About 600 to 900 lines: WebSocket framing, a `connect.ServerStream` implementation, a connect-es `Transport` |
| Protocol | Connect envelopes plus a documented 4-byte stream id; Go-to-TS interop tested by its author | Same envelopes; we design and test the framing ourselves |
| Missing pieces | Keepalive and flow control (we need them at the application level anyway); read limit (one option) | Same, plus everything else |
| Risk | Young, one maintainer, dormant, 0.x; coupled to connect-es protocol internals | Our bugs, our maintenance |
| Exit | Apache-2.0: vendor or fork if it stalls; the wire format is documented, so a replacement can be wire-compatible | Not applicable |

### 8.4 Recommendation

**Depend on connect-bidi-web, pinned exactly (Go module version, npm 0.3.0), behind one seam per side, after migrating klados to connect-go v2.**

Main reason: it is already the protocol we would otherwise write, Connect envelopes over a WebSocket, tested for interop between a Go server and a TypeScript client, and it is small enough (about 2,000 lines of non-test Go including its shared protocol packages, about 600 lines of TypeScript for the WebSocket and composite transports) to vendor if the author stops maintaining it. What it lacks, keepalive and backpressure, are things a transport cannot do well for us anyway: whether the page is keeping up is only known after our store has applied a message, which is why heartbeats and credits are in the Session protocol (section 7) and not in the transport.

Conditions that come with the recommendation:

- Seams: server `realtime.Mount(mux, server)` mounts the handler at `/websocket`; client `createRealtimeTransport()` builds the WebSocket transport used **only** by the `RealtimeService` client. Every other client stays on the existing fetch transport, so the library's blast radius is one RPC.
- Contract tests in CI: a Go client (the library's Go transport) against our server through the real middleware chain, and the TypeScript transport against a Go test server, so an upgrade or a fork is checked.
- Set `WithReadMaxBytes(1 << 20)` and accept options with the dev origin.
- If the owner prefers, vendor a fork into `third_party/` from day one instead of depending on it. Same code, no upstream risk, small maintenance cost (question 1).

### 8.5 As built (task 2)

- **Pinned versions.** Go module `github.com/sudorandom/connect-bidi-web v0.3.0` (the tag that matches the npm release; the commits after it are untagged) and npm `@sudorandom/connect-bidi-web` `0.3.0`, exact. They work unchanged with connect-go v2.0.2, `@connectrpc/connect` 2.1.2 and `@bufbuild/protobuf` 2.12.1. `github.com/coder/websocket` moved from v1.8.14 (indirect) to v1.8.15 (direct). The library's `go.mod` also names `quic-go/webtransport-go` for its WebTransport package; klados never imports that package, so it appears only in `go.sum`.
- **Seams.** `internal/realtime/transport` (`Mount`, `NewClientTransport`, `Path = "/websocket"`) and `frontend/src/lib/realtime/transport.ts` (`createRealtimeTransport`). `Server.registerConnect` builds the `*connect.Server` once and hands it to both `connecthttp.Mount` and `transport.Mount`, so the WebSocket route sits on the same mux behind `cors`, `requireToken` and `loopbackOnly`; `coder/websocket` then checks Origin once more against `Options.AllowedOrigins` (`"*"` turns that second check off). The WebSocket handler could carry any RPC of that server, but only `RealtimeClient` dials it. `connecthttp` does not serve `Session` at all (see below).
- **Three library gaps, closed inside the seams.**
  1. The server sets the WebSocket read limit to unlimited and checks `ReadMaxBytes` only after buffering a whole message. `Mount` sets `WithReadMaxBytes(1 MiB)`, which ends the Session with a clean `resource_exhausted`, and wraps the hijacked connection in a frame-header guard that drops the connection once one client message passes the limit plus 64 KiB of envelope overhead, so nothing larger reaches memory (the library still queues up to 64 messages per stream). WebSocket compression stays off, so wire length is message length. Without this, `klados serve` (no token) let anyone make the server buffer an arbitrarily large message.
  2. Its gzip decompression is unbounded: a 4 KB message can inflate to gigabytes. `Mount` replaces the `gzip` compressor with one that stops at the read limit.
  3. The TypeScript transport ignores the call's `AbortSignal` on streams, so aborting a Session whose connection has gone silent would neither end the iteration nor close the socket. connect-es reacts to an abort by throwing into the request iterator; `RealtimeClient`'s request stream is its own iterator, so that throw reaches the library, which resets the stream and closes the socket.
- **One socket per Session** (`connectionPerStream` on both clients): a Session's end closes its socket, and nothing shares it. The guard enforces it: it unmasks the first bytes of every client message (data frames only, so an interleaved ping cannot feed it) to read the library's stream id and drops a socket that opens a second stream, because the library starts an RPC for every new id without limit.
- **No unbounded waits or counts.** Every server write has a 30 s deadline (a Session blocked in `Send` cannot run its heartbeat check, so a peer that stops reading is dropped by the write itself), and `session.Config.MaxSessionsPerPeer` (64) caps concurrent Sessions per remote address with `resource_exhausted`, which the client exposes as `lastError`. Per address rather than global, so in `klados serve` one anonymous client can exhaust only its own address; on the desktop every window shares loopback and the cap is a leak guard, as before. Remaining exposure until `serve` has authentication: many source addresses, or a reverse proxy in front that makes every user one address.
- **The Session is reachable only through the WebSocket.** `registerConnect` mounts the connect handlers through `transport.WithoutRealtime(mux)`, so `connecthttp` serves every service except RealtimeService and the 1 MiB bound holds for every path to a Session. Go tests drive the Session in process. The other RPCs keep `WithReadMaxBytes(0)`; bounding them is a server-wide decision for whoever hardens `serve` (audit C1).
- **Contract tests run in the gate.** `internal/realtime/transport/transport_test.go` drives `Mount` with the library's Go client. `internal/server/realtime_test.go`, plus `/websocket` in `server_test.go`'s WebSocket probes, go through the real middleware chain: no token, a foreign Host and a foreign Origin are refused, and the right ones open a Session over WebSocket and h2c. `frontend/src/lib/realtime/__tests__/session.contract.ts` runs the real TypeScript transport, in a Node environment, against `internal/realtime/transport/contractserver`, which `pnpm test` builds with the Go toolchain on `PATH` (vitest.contract.config.ts). Between them: credits under a client that stops acking, heartbeats in both directions, reconnect after a dropped and after a silent connection, topics, oversized and over-inflating messages, the origin check.

---

## 9. Every other consumer of watch events

| Consumer | Today | New | Notes |
|---|---|---|---|
| Resource list page | `ResourceStore`: list RPC + topic + `StartWatch`/`StopWatch` | View | Section 10 |
| Port-forward page (`ResourceList` with a frontend-registered virtual descriptor) | Local array, refetched on `portforward:{ctx}:updated` | Preferred: port-forwards become a server-side virtual Source and a View. Interim: a local-rows adapter that implements the same `ViewStore` interface over an array. | Small data; either is fine |
| Events page (`EventStreamPage`) | `ResourceStore` on `core.v1.events` | View on `core.v1.events`, default sort by last timestamp descending | Events are the highest-churn kind; the coalescing tick matters here |
| Detail drawer | `store.items.find(...)` over all items on every change (`ResourceListPage.svelte:111-123`) | `WatchObject` → `ObjectState` (stripped object bytes, overview cells, action disabled flags) | Served from the list's Store, no extra API traffic, also while the list still loads (section 9.2) |
| Detail page | One-shot `GetResource`, not live | `WatchObject`; if no Store covers the object, a single-object Source (`fieldSelector metadata.name=...`) | Becomes live. YAML editing still uses `GetResource` for the full object |
| Events tab and pod diagnosis banner | `StartWatch(events, ns, "")` + topic + `GetEvents`, client-side filter by `involvedObject.uid` | One shared Source on `core.v1.events` with `fieldSelector involvedObject.uid=<uid>`, as a small View | Tiny, exact; banner and tab share it. `GetEvents` can go |
| Terminal panel pod status | `resourceCache.findByNamespaceName` plus 2 s `GetResource` polling | `WatchObject` | Polling goes |
| Header namespace dropdown | `StartWatch(namespaces, "", "")` with replay as `ADDED`, never reconciles deletes | View on `core.v1.namespaces`, columns `[name, phase]`, limit up to 10,000 | Above that the dropdown switches to type-ahead using the View filter |
| Related tab | `resourceCache.findByOwnerUID` scans whatever happens to be cached in the webview; incomplete and stale | Server-side related query: each Store keeps an owner-UID index; the query searches warm Stores in that context, and starts namespace-scoped Sources for the owner kind's known children (Deployment→ReplicaSet→Pod, CronJob→Job→Pod, StatefulSet and DaemonSet→Pod and ControllerRevision, Service→EndpointSlice); results are live views grouped by GVR | Changes semantics from "what you happened to have open" to "complete for known children" (question 9) |
| Helm releases | Virtual watch source emitting `SYNC_START`/`SYNC_END` topics with no consumer | Virtual Source feeding the Store (`Replace` on snapshot) | Fixes releases lingering after a resync |
| Plugin `k8s.watch` (Wasm host API) | `StartWatch` + `Hub.On` with a non-blocking channel that silently drops, unreferenced `StopWatch` on unload; delivery broken anyway because of the `plugin_on_event` ABI mismatch | Internal subscription API: `Store.Subscribe(ctx, key, consumer)` delivers a bracketed snapshot then changes as object bytes into the plugin's executor queue (bounded, latest wins per key, overflow triggers a fresh snapshot); requires `watch` permission; context passed explicitly | No working plugin depends on today's behaviour |
| Plugin `ctx.k8s.watch` (frontend plugins) | `Events.On` + `StartWatch(..., "")` | Session subscription kind "object stream" (snapshot then full objects) with a hard cap (proposed 2,000 objects; above that the subscription fails and points plugins at views) | Question 10 |
| Plugin `ctx.events.subscribe` and `events: true` (Wasm) | Any hub topic, including other resources' watch payloads | Topics on the Session, allow-listed to the lifecycle events the plugin spec names | Closes the audit's wildcard leak |
| CRD watch in `internal/cluster/crd_watch.go` | Hand-rolled watch loop | Can become an internal consumer of a CRD Source later | Not required for this redesign |
| Small UI events: `status:{ctx}:connection`, `cluster:{ctx}:health`, `cluster:{ctx}:permissions`, `metadata:{ctx}:cluster`, `discovery:{ctx}:resources`, `portforward:*`, `drain:*`, `volumebrowser:orphans:*`, `config:updated`, `kubeconfigs:updated`, `plugins:loaded`, `plugin:*`, `panel:*` | Hub topics over `EventService.Subscribe` with stream swapping | `SubscribeTopics` on the Session, acknowledged in-band (no gap between "subscribed" and the first event); `EventService.Publish` restricted to `panel:` | Contract: topic payloads are hints ("refetch"), not state. Consumers refetch on `TopicOverflow` and on reconnect |
| Cluster overview | `GetClusterHealth` and metrics RPCs plus the health topic | Unchanged (topic moves to the Session) | No watch involved |
| One-shot `ListResources` (panels, plugin `listResources`, aggregate logs) | Unary list | Unchanged. Optionally served from a warm Store later | Not a watch consumer |
| Logs and exec WebSockets | Own WebSockets | Unchanged | Byte planes; out of scope |

### 9.1 As built (task 7)

Every consumer below is reached only with the "new list engine" setting on; with it off the old components run unchanged. Switch points: `routes/ResourceListRoute.svelte`, `ResourceDetailRoute.svelte` and `EventStreamRoute.svelte` (route level); `liveDetail()` context reads in `ResourceDetail.svelte` (events and Related panels, pod banner), `OverviewPanel.svelte` and `ActionsToolbar.svelte`; one branch each in `BottomPanel.svelte` and `PanelWindow.svelte` (logs and terminal tabs), `cluster.svelte.ts` (`startNamespaceWatch`) and `ClusterOverview.svelte` (health topic). `realtime/__tests__/old-pipeline-guard.svelte.test.ts` fails if any of them reaches a `watch:` topic, `StartWatch`, `StopWatch`, a list RPC or `GetEvents`.

- **Drawer, detail page:** `ObjectStore` over `WatchObject` with the object and the descriptor's `overview:<label>` and `action:<name>` cells; `LiveResourceDetail` provides them to the panels through `live-detail.ts`, so cel-js is not used for them. The watch follows the name, so a recreated object replaces the shown one; a deleted one stays on screen with the "no longer exists" banner. Rows-only Stores fall back to `GetResource`. The drawer opens in the click's frame: the row hands over its uid, namespace, name and visible non-plugin cells (`row-preview.ts`), and until the object arrives the drawer shows them under the same header with a thin loading bar and "Loading details…" (`LiveDetailPreview`, `[data-detail-preview]`); the object then replaces the preview without remounting the drawer. Only the object of the current selection is shown (target, name, namespace, and kind when known), so closing or clicking another row before an object arrives never shows the wrong one; a missing object closes the drawer with "Resource not found". A detail page reached from a Related row gets the same preview through a one-shot handoff; one opened from a link says "Loading...". Secrets: the cached object lists the keys with blanked values (`redacted_fields`); `LiveSecretPanel` reads the values with `GetResource` only when the user reveals or copies one, and drops them when the Secret's uid or resourceVersion changes.
- **Events tab, pod banner:** `ViewObjects`, a small view (`involvedObject.uid=<uid>`, the object's namespace) whose window rows are fetched as objects with `FetchObjects` and cached by `uid@version`. The banner opens its view only while the pod is unhealthy.
- **Related tab:** one owner-UID view per known child kind (`components/detail/related.ts`, at most four, namespace-scoped, closed with the tab), rows only. Warm Stores of other kinds are not searched: the `Store` interface has no owner index or enumeration, so owners outside the table show "no known child kinds". `internal/realtime/related/` was not needed.
- **Event stream page:** the newest `Limits.max_window_rows` events of a view sorted by `Last seen` descending; a single-severity toggle becomes a `cel:` filter (`type == 'Warning'`), kinds, reasons, search, grouping and the timeline work on the loaded rows, and the header says "Newest N of M" when more match.
- **Namespace dropdown:** a rows-only view on `core.v1.namespaces`; above one window the names come from `ResolveKeys`, re-read on every window the view sends.
- **Logs and terminal tabs** follow their pod through an object watch (`LivePodPanel`); the volume browser's pending terminal no longer polls.
- **Cluster overview:** the health topic rides `SubscribeTopics`, refetching on `TopicsSubscribed` and when the server refuses topics.
- **Bulk actions:** `ViewSelection.resolve()` runs when the dialog opens, which shows the exact count and a sample; execution posts that frozen list to `POST /bulk/{op}` (500 targets per request, `internal/server/bulk_handler.go`, `internal/services/bulk.go`) with UID preconditions: a delete precondition, and `metadata.uid` in label, annotation and scale merge patches. Objects replaced meanwhile come back `replaced` and are listed. Above 5,000 objects the dialog asks for a second confirmation; above `max_resolve_keys` it refuses and asks to narrow the filter. Bulk export of an explicit selection is gone; the list's Export covers the filtered view.
- **Export:** `GET /download/view` and `POST /save/view` (desktop save dialog) carry the whole `ViewQuery` as protojson, wait for the view to settle, and stream the stored objects in view order (`internal/server/download.go`); rows-only objects are skipped and counted.
- **Setting:** `experiments.load()` adopts `experimental.newListEngine` from `GetConfig` before the first list opens; localStorage mirrors it for first paint and pop-outs. Writing it needs `ConfigService.SetNewListEngine`, which the proto does not have yet; the facade calls it once it exists.
- **Protocol wishes from task 5:** none was needed.

### 9.2 Which Store serves an object watch (after the owner's report on a loading list)

The owner clicked a Secret while the Secrets list (1,159 objects, 45 MB, 13 to 18 s) was still loading: nothing happened for 1.8 s, then the drawer appeared. Two causes. The drawer rendered only once the watch had delivered the object, and the watch used a covering Store only once it was `LIVE` (`Stores.Lookup`), so for a Store still in its first load it started a single-object Store (`metadata.name=<name>`) with its own list and watch, which shared the link with the big download (32 KB took 1.8 s) and stayed warm with its watch for the 2-minute grace afterwards, one per object clicked.

**The rules (normative text on `realtime.Objects` in `internal/realtime/objects.go`, checked by `RunObjectsConformance` on the reference and the real implementation):**

- **Covering Store:** the cluster-wide Store of the kind, else the Store of the object's namespace, both without field selector, if it exists (referenced or in its grace period, `Stores.AcquireExisting`), in any state but `FORBIDDEN` and `TOO_LARGE`. The watch takes a reference for its lifetime and never starts one.
- **The object is in the covering Store already, even mid-load:** served at once from it, and followed there. The watch's status is the Store's (`SYNCING` with `exists` set means "from a list whose first load still runs": its changes follow once the load has completed and the Store's watch runs; the client shows it as a live object). No other request is made. This is the drawer opened from a row: the row came from that Store.
- **Not there yet, the covering Store still loading** (`SYNCING`, `RELISTING`): the object may arrive later in the load, but waiting for the end of a 15 s load to learn that it exists or not is worse than one small request, so the watch does both: it holds a dedicated single-object Store meanwhile and serves whichever has the object first. The dedicated Store's answer counts as soon as it has loaded, including "missing" (the drawer closes with "Resource not found" without waiting for the list). Meanwhile the client shows what it already has (section 9.1: the row, or name and kind for a link) and "Loading details".
- **The dedicated Store is released** as soon as it can tell nothing more: once the covering Store holds the object at the needed fidelity and at least as new (resourceVersion of the same object, parsed as an integer), or has finished loading without it while the dedicated Store does not have it either. While the dedicated Store holds a newer state than the covering one it stays, so the drawer never steps back to an older version.
- **The covering Store finishes loading without the object:** the object is missing (`LIVE`, `exists` false), unless the dedicated Store still holds it, in which case it is served from there until the covering Store's watch catches up.
- **The covering Store is dropped while the watch is open:** it cannot be evicted for the idle bound or the grace period while the watch holds it. If the budget refuses it (`TOO_LARGE`, records cleared) or a 403 makes it `FORBIDDEN`, the watch lets it go for good and continues on a dedicated Store (one object fits the budget; a namespace-scoped list may be allowed where the cluster-wide one is not). If it drops to rows-only it still serves cells, and a watch that wants the object gets it from a dedicated Store, below.
- **Stores that hold less than the full object:** `Objects.Watch` takes the fidelity the client needs (`FidelityFull` with `include_object`, `FidelityNone` for cells only, the terminal and logs tabs), and `Record.Fidelity()` says what a Record holds (`None` for rows-only, `Metadata` for the metadata-only Stores of a later step, `Full`). A covering Record below the need is served at once (its cells, and later its metadata) and a dedicated Store supplies the rest; `Current` returns the best Record held, higher fidelity first, then newer. `ObjectState.fidelity` says which one the client got. `Full` is the stored object of section 5.3, which is the same in every Store: the fields `realtime.Redacted(gvr)` names (`data` and `stringData` of a Secret, `binaryData` of a ConfigMap) hold keys with blanked values everywhere, so a dedicated Store would not have them either and none is started for them. `ObjectState.redacted_fields` names them, and revealing a Secret value stays an explicit `GetResource` when the user asks for it (section 9.1); values never arrive through the cache or a watch.
- **No covering Store at all** (a detail page opened from a link, a bookmarked URL, a kind no list has open): the dedicated single-object Store, as before.

**Bound on single-object Stores (item 3 of the report).** With the rules above, clicking through the rows of a list never starts one, loading or not. Those that do start (the cases above) are stopped as soon as their last watch goes: a Store keyed by `metadata.name=` has no grace period (`Stores.Acquire`, Stores suite case "a single-object Store has no grace period"). So there are at most as many as open object watches that need one, at most `Limits.max_object_watches` (256) per window and in practice one per drawer, detail page or pod tab, and none stays warm; the bound on warm Stores (section 5.4) never sees them. `TestChurnKeepsAtMostMaxIdleWarmStores` now checks that 5,000 watch-and-release cycles leave no Store and no Source.

**Reproduced** with `e2e/browser.mjs`, group `drawer`, against `--fake-cluster pods=1500,churn=0,ttfb_ms=2000,link_bytes_per_s=20000` (`link_bytes_per_s` is one link all responses share, so the single-object request competes with the load as on the owner's cluster; `bytes_per_s` paces each response alone and could not show it). Before (the code of `audit/wave-9` with only the fake's new key): the drawer appeared 26 animation frames, 447 ms, after the click, once a single-object Store (`…/ns-003?metadata.name=pod-0000003`: `rt.store.acquire fresh=true state=SYNCING`, its own list and watch) had answered over the shared link. After: the drawer shows the row 1 frame after the click (8 to 38 ms), the object follows 38 to 60 ms after the click while the list is still loading, `rt.objects.watch … covering_state=SYNCING covering_has_object=true dedicated="" why=covering_has_object`, no `metadata.name=` Store or Source at all, and an update of the pod at the source appears in the drawer once the list's Store has finished loading and its watch runs (about 40 s into this throttled load). Bulk counts come from the resolved keys, so `KeysPage.view_version`/`total` stay unused; above the 100k key cap a bulk action is refused rather than frozen in several reads; export does not go through `ResolveKeys`; the remaining three (a structured "computing" signal, facets under the filter, cancellation) affect no consumer here.

---

## 10. Frontend consequences

### 10.1 Transport client

A `RealtimeClient` singleton per window (`frontend/src/lib/realtime/`) owns the Session:

- Creates the `RealtimeService` client on the WebSocket transport (only this client uses it).
- Runs the connection state machine (`connecting → open → reconnecting → open`, or `failed` on 401), with jittered backoff, `Hello` and replay of live subscriptions on every connect.
- Dispatches messages by subscription id. **Every subscriber callback runs inside its own try/catch**; an exception is logged and affects only that subscriber. This fixes today's "one throwing callback breaks the stream".
- Does credit accounting: counts applied bytes and sends `Ack` from a `requestAnimationFrame` callback.
- Exposes `connectionState` as a reactive store.

The existing `Events.On` shim (`wails-runtime.ts`) keeps its API for topics during migration and is re-implemented on top of `SubscribeTopics`.

### 10.2 `ViewStore` replaces `ResourceStore`

```ts
class ViewStore {
  status: ViewStatus           // live, syncing, ...
  total: number
  offset: number
  rowIds: Uint32Array          // the current window, in order
  rows: Map<number, Row>       // row cache, $state.raw, bounded to window + overscan
  open(query); update(partialQuery); setWindow(offset, limit, anchorUid?); close()
  rowAt(index): Row | undefined   // undefined = not loaded yet -> skeleton row
}
```

No arrays of Kubernetes objects, no deep proxies, no per-batch rebuilds. Applying a `WindowState` replaces `rowIds` and upserts or forgets a few rows.

### 10.3 The virtualized list

TanStack Virtual gets `count = total`. On every change of the virtual range, the list calls `store.setWindow(start − overscan, end + overscan, anchorUid)` (debounced to an animation frame), with overscan of about two screens. Rows not yet loaded render as skeletons. On loopback a window round-trip is a few milliseconds, so skeletons appear only during fast scrolling of very large lists. When `offset` comes back different from the request (anchoring), the list adjusts `scrollTop` by the difference times the row height. Scroll position restore (`sessionStore` scroll position) keeps working because it is offset-based.

**As built in step 1 (after the real-cluster findings):**

- **Pinned row.** The row under the pointer does not move. `ViewTable` hands `ViewStore.setPin` the index of the row to keep in place: the row under the last pointer position, else the active row while the grid has focus and the keyboard moved it last (keyboard users; a click's focus outlives the pointer and would otherwise hold the list off its top for good), else the selected row when it is on screen; the window anchors on it (`anchor_uid`, `anchor_index`), also at the top of the list, and the scroll correction keeps it at the same screen position when rows are inserted or removed above it and when the sort is applied at the end of a load, however far it moves (the click lands where the user aimed). Without a pin the first visible row anchors once the list is scrolled, as before. When the pinned row itself goes, the server's nearest-neighbour fallback keeps the neighbour in place and the pin moves to whatever is under the pointer at the next frame. The list cannot scroll above its top or past its end, so a pinned row near either edge of a short list can still move by the rows that do not fit.
- **What the list draws while it loads.** `ViewStore.shownStatus` is the status once it has held for 400 ms (`SETTLE_MS`); syncing, computing, live, partial, polling and the errors the user acts on (a failed view, a refused connection, a query that does not compile) are drawn at once, everything else (connecting, reconnecting, relisting, forbidden, unsupported, too large, a retrying error, cluster disconnected) only once it held, so a state about to change is never on screen. `ViewStore.body` is `rows` whenever there are rows, `status` for a blocking shown status, `empty` ("No resources found") only when the current query is live (or partial or polling) with total 0, or before its first status when the same scope has already loaded (a filter that matches nothing, without a skeleton in between), and `skeleton` otherwise: a window with total 0 while syncing is skeletons, not "empty".
- **Load order and progress.** While `WindowState.provisional_order` is set the toolbar says "in load order" and the sorted column's arrow is dimmed with a tooltip; when it clears, "sorted by <column>" shows for a moment and the column header lights up (`ViewStore.sortApplied`). The status chip reads "Syncing 300 of 1,159" with a progress bar from `ViewStatus.loaded` and `expected`, "Syncing 512 objects…" when the size is unknown (or from `synced` of an older server); progress-only statuses arrive at most once a second and the chip uses tabular figures, so the number does not jitter.

### 10.4 Selection and "select all"

The selection holds UIDs, not objects:

- `{mode: "explicit", uids: Set<string>}` for clicks and shift-ranges. A shift-range across rows that are not loaded asks the server to resolve the range (`ResolveKeys` with an offset range).
- `{mode: "allMatching", viewId, queryRev, except: Set<string>}` for "select all". The header shows "All 12,345 matching rows selected". A query change clears the selection, as a namespace change does today.

### 10.5 Bulk actions

`BulkActionBar` actions first call `ResolveKeys` to **freeze** the selection into an explicit list of `{uid, namespace, name}` at confirmation time. The dialog shows the exact count and a sample of names. Execution deletes exactly those, using `DeleteOptions.Preconditions{UID}` so an object that was deleted and recreated under the same name in the meantime is not touched. The server executes in bounded parallel batches and reports progress. A hard cap (proposed 5,000 objects per action) is applied unless the user confirms again (question 6).

### 10.6 Export

Export runs on the server, from the Store, for the current query. On desktop the server writes straight to a file chosen with the native save dialog (the `server.Desktop` interface already has file dialogs). In `klados serve` it streams a download over a plain HTTP GET behind the same middleware. The exported objects are the stored, stripped objects without klados-injected fields (question 8). Today export serialises the webview's enriched copies.

### 10.7 Saved filters and smart search

`SmartSearch` keeps its parser and UI. It sends structured terms in `UpdateView.filter`, and fetches suggestion counts with `GetFacets`. Saved filters apply by setting the filter. "Copy names" of the selection uses the loaded rows for explicit selections and `ResolveKeys` for `allMatching`.

### 10.8 What else changes in the frontend

- `resourceCache` goes away (Related tab and terminal move to server queries and object watches).
- `columnStore` passes column ids to the View. Sorting is a View property, sent to the server.
- Sparkline metrics polling uses the names of the window's rows, as now with `visibleKeys`.
- cel-js and `evalExpr` are deleted once overview fields and `disabledWhen` arrive from the server.
- Plugin list column components get `{value, inputs, ref, ctx}` (section 6.6). Each one renders inside a `<svelte:boundary>` so a throwing plugin component breaks only its own cell.

---

## 11. Security and multi-client correctness

- **Middleware.** The WebSocket handler is mounted on the same `http.ServeMux` as everything else, so it is wrapped by `cors`, `requireToken` and `loopbackOnly` in that order (`internal/server/server.go:134-140`). The upgrade is a same-origin GET that carries the per-launch cookie, so the token check applies. The Host allowlist applies to the upgrade request like any other. Origin is checked a second time by `coder/websocket` itself.
- **Isolation between windows.** Each window and pop-out has its own Session. Views, object watches and topic subscriptions belong to a Session and die with it. Sources and Stores are shared, with reference counts. No client call can affect another client's subscriptions; today's global `StopWatch` has no equivalent.
- **Publish.** Clients may publish only `panel:*` topics (pop-out coordination). Server-originated topics can no longer be forged.
- **Plugins.** Plugin code never runs on the ingest path or a Session writer. It sees objects only through permission-checked APIs, with explicit cluster context.
- **Limits** per Session (section 7.7) bound what one client can make the server hold at a time; what it leaves behind is bounded process-wide (warm Stores and Views, section 5.4), and one query starts at most 32 namespace-scoped watches (section 5.2).
- **Not addressed here:** authentication for `klados serve` (audit C1) and per-user RBAC. If `serve` later gains per-user identities with impersonation, Source keys must include the identity, because two users may see different objects (question 12).

---

## 12. What gets deleted

At the end of the migration:

- `internal/watcher/` entirely (`WatchManager`, grace timers, `VirtualWatchSource`, `SYNC_START`/`SYNC_END`, its go-deadlock mutex).
- `ResourceService.StartWatch`, `StopWatch`, `ListResourcesWithVersion` RPCs and their handlers and facades; `GetEvents`.
- `watch:{ctx}:{gvr}:{ns}` and `:resync` topics, and the 75 ms coalescing, per-event marshal and backlog machinery in `internal/server/hub.go` (the Hub stays as a small in-process bus for topics).
- `EventService.Subscribe` and the stream-swapping multiplexer in `frontend/src/lib/transport/wails-runtime.ts`.
- `frontend/src/lib/stores/resource.svelte.ts` (`ResourceStore`) and `resourceCache.svelte.ts`.
- Client-side filter and sort in `ResourceList.svelte` (`filterItems`, the CEL sort), and the `items` prop carrying full objects.
- `cel-js` and `evalExpr` in `frontend/src/lib/registry/index.ts`.
- The plugin enricher deep-merge (`internal/plugin/enricher_adapter.go`) in favour of namespaced output.
- Stale documentation: the stream description in `proto/klados/v1/event.proto`, the Events section and data-flow diagram in `CLAUDE.md`, and the watch parts of `docs/ARCHITECTURE.md`. These are updated in the last task.

---

## 13. Migration path

Each step leaves the app working and can be merged on its own.

1. **connect-go v2.** Run the migration tool, regenerate, fix the one manual item. No behaviour change. Update the Nix flake and the mise pins for the v2 plugin.
2. **Contract and skeleton.** Add `proto/klados/v1/realtime.proto`, mount the WebSocket handler behind the middleware, implement `Hello`, `Ping`/`Pong`, `Ack` and reconnect on both sides, plus contract tests. Nothing uses it yet except a connection indicator in a debug view.
3. **Server cache and views** behind the Session, with no UI consumer: Sources (reflector + ingest pipeline + health), Stores (Records, Replace diff, budget, lifetime), projection (cel-go, Go enrichers), Views (filter, sort, window, facets). Tested with fake ListerWatchers and the synthetic load generator.
4. **Resource list on the new engine**, behind a setting ("new list engine") that defaults to on in development builds. `ResourceListPage`, `ResourceList`, selection, bulk actions, export, search and saved filters move to `ViewStore`. The old path stays for every other consumer and as a fallback.
5. **Other consumers:** drawer and detail page, events tab and banner, namespace dropdown, Related tab, events page, Helm Source, terminal panel. Flip the setting's default to on.
6. **Plugins:** asynchronous executor for Wasm enrichers, namespaced output, plugin column `inputs` and `needsObject`, internal subscription API for Wasm `k8s.watch`, capped object stream for frontend plugins.
7. **Topics onto the Session.** Re-implement `Events.On` over `SubscribeTopics`, restrict `Publish`, delete `EventService.Subscribe` and the stream multiplexer.
8. **Delete the old path** (section 12) and the setting; update documentation.

Steps 3 and 4 can overlap once the contract from step 2 exists (see section 19).

---

## 14. Testing

### 14.1 Without a cluster

- **Store and Source:** drive a real `cache.Reflector` with a fake ListerWatcher (`cache.ListWatch` with functions returning synthetic lists, and `watch.NewRaceFreeFake()` for events). Cases: add, update, delete; a delete missed and then reconciled by a relist (the lingering-pod case); 410 mid-stream leading to relist and Replace; bookmarks; 403 and 404 leading to `FORBIDDEN` and `UNSUPPORTED` with bounded retries; reconnect after cluster disconnect; grace-period start and stop with timer identity; budget eviction and rows-only mode. Fake clients are reported as not supporting WatchList (`reflector.go:362-367`), so the paginated path is tested by default; a test ListerWatcher that implements `IsWatchListSemanticsUnSupported() false` covers WatchList (as client-go's own `reflector_watchlist_test.go` does).
- **Projection:** a golden test that compiles every built-in descriptor expression with the new compiler and evaluates it against fixture objects for that kind. This catches the class of bug where an expression renders blank. Cost-limit tests with hostile expressions.
- **Views:** property-based test. Random sequences of Store changes, query changes and window moves, compared against a naive reference (filter and sort the whole set, slice the window). The window, total and anchor behaviour must match the reference after every step.
- **Session protocol:** in-process, using connect-go v2's `connectinprocess` transport (no network): credits respected, coalescing under a slow consumer (acks withheld), hidden-window behaviour (no acks → no view traffic, heartbeats only), reconnect yields fresh state, `query_rev` discards stale states, per-Session limits, topic overflow.
- **Through the real stack:** an `httptest` server with the real middleware chain and the library's Go WebSocket client: token cookie required, foreign Host rejected, bad Origin rejected, oversized client message rejected.
- **Frontend:** `RealtimeClient` against a scripted fake transport (connect-es `createRouterTransport`; I believe it supports bidi streams but did not verify): throwing callbacks are isolated, reconnect replays subscriptions, acks follow animation frames. `ViewStore` and the list component against canned `WindowState` sequences, including anchoring. Test setup should make any unmocked RPC throw instead of reaching a real server (the audit found tests that do real fetches).
- **Plugins:** an enricher that loops, traps, returns huge output, or calls back into the host; the list stays live, the breaker opens, built-in cells are unaffected.

### 14.2 Load test with synthetic objects

A synthetic Source (same package as the real one, fed by a generator instead of a reflector) plus a `--fake-cluster` development flag that registers it, so both automated tests and the owner can run the app against 100k pods without a cluster.

As built (task 6) the generator is a fake API server rather than a Source: `internal/realtime/synthetic` serves generated objects as paginated lists and resumable watches, in process (`Cluster.Connector`) or over HTTP (`Cluster.Handler`), and the real reflector Source reads it, so decoding, the reflector, 410 handling and relists are under test too. `--fake-cluster` runs that server and points the whole app at it through a kubeconfig, so the cluster Manager and the old list path work on it as well. The load test is `mise run load:realtime`; its figures are in section 19, "Task 6 as built". Not built: the event-flood and rollout-storm profiles, scrolling and filtering clients, and the Playwright run.

- **Generator:** N pods across 40 namespaces with realistic shape (the template from the appendix), and churn profiles: steady (1,000 updates/s), rollout storm (10% of pods replaced within 30 s), event flood (`core.v1.events` at 5,000/s).
- **Clients:** K simulated Sessions (1 to 8) doing random scrolling, sort changes and filter changes; one deliberately slow client (acks delayed by 2 s); one that disappears without closing.
- **Assertions:** heap per object within budget (fails if Record size regresses by more than 20%); ingest p99 latency; `WindowState` latency p99 under 200 ms at 100k with steady churn; no queue grows without bound (pending key sets, topic queues); the final window equals the reference after churn stops; no goroutine leak after Sessions close and grace periods expire.
- **Where it runs:** a 10k variant in CI on every change to `internal/realtime`; 100k and 250k variants as a mise task (`mise run load:realtime`) run before releases. Results are written as a benchmark file so regressions show as diffs.
- **Browser end to end:** Playwright with Chromium against the server running `--fake-cluster`: scroll to the middle of 100k rows, sort, delete a row while scrolled, select all and bulk-delete (against the fake), hide and show the window. WebKitGTK cannot be driven headless on this machine (the audit hit the same problem), so the desktop webview needs a manual check list.

---

## 15. Limits of this design

- **Per kind, desktop:** comfortable to about 100k objects in the default form (about 580 MB), to about 250k in rows-only form. Beyond about 200k the list shows a warning and suggests namespace scoping. 1M is possible only in rows-only form and is gated behind an explicit "load anyway" because of the API server cost below.
- **Cold sync time** is bounded by API transfer and single-goroutine JSON decode: about 7 to 10 s at 100k pods, about 70 to 100 s at 1M. Typed protobuf for hot kinds would cut decode about eightfold (section 5.1).
- **API server cost** of a cold list is the same as `kubectl get pods -A`: about 790 MB at 100k pods in JSON. klados shares it across windows and keeps Sources warm, but cannot make it smaller.
- **Churn:** roughly 140 µs of server CPU per changed object (decode, enrich, cells, serialize), so about 7,000 changes per second per core, spread over the worker pool except for the serial decode. The webview's cost does not grow with churn: at most one `WindowState` per View per tick.
- **Plugin enrichers** are best effort: their cells can lag behind built-in cells by the plugin's queue depth.
- **Cross-cluster views** (one list across several clusters) are not part of this design; a View is scoped to one context.
- **Memory estimates** are based on a synthetic, homogeneous pod. CRDs with large status blocks, events and big ConfigMaps will vary. The budget accounting uses real byte counts, so the limits hold even where the estimates are off.

---

## 16. Alternatives considered and rejected

- **Patch the current pipeline** (the audit's minimum set: no stream swapping, buffer-and-replay during lists, gap callbacks, reference counts, backoff). About three days of work and correct for small lists, but the webview still holds everything and list and watch stay split. The owner chose to redesign.
- **Kubernetes Table API.** Rejected by the owner: it caps what plugins and users can put in columns.
- **Keep full objects in the webview, but faster** (`$state.raw`, Web Worker parsing). It still moves 490 MB and parses it at 100k pods, and sorting by a CEL column still needs every object on the client.
- **`SharedIndexInformer` instead of a raw reflector.** It works, but it duplicates our buffering with unbounded per-handler queues, and it constrains the stored type. Kept as a fallback if the raw reflector proves awkward.
- **Store `unstructured` objects in the cache.** 30 to 54 KB per pod, 3 to 5.4 GB at 100k (measured).
- **Typed informers or protobuf for all built-in kinds.** 8 µs instead of 68 µs to decode, but a second code path, and CRDs stay JSON. Deferred until real measurements justify it.
- **Event-based deltas** ("insert at index 4,812") instead of window state. They cannot be coalesced or dropped safely, and need replay after reconnect, which is the failure mode we are leaving.
- **Server-stream plus unary control RPCs** (no bidi). Workable, but the owner chose bidi, and over HTTP/1.1 it costs extra connections and loses ordering between "subscribed" and the first event.
- **WebTransport.** Needs HTTP/3 over TLS end to end; webview support and loopback TLS make it a poor fit today.
- **A hand-rolled JSON protocol over the WebSocket.** Rejected by the owner.
- **An embedded database (SQLite, DuckDB) for sorting and filtering.** A heavy dependency; sorted slices handle 100k rows in tens of milliseconds.
- **Evaluate CEL only for visible rows, on demand.** You cannot sort or filter by a column you have not evaluated for every row.
- **Keep cel-js for single-object panels.** Two engines that disagree on what an expression means; one must go.

---

## 17. Risks and what I am least sure of

1. **connect-bidi-web's future.** Dormant for three and a half months, one maintainer, 0.x, and it relies on connect-es protocol internals. Mitigations: the seam, contract tests, the option to vendor. Highest non-technical risk.
2. **The connect-go v2 migration** has a small surface according to the tool, but I did not run the full two-pass migration and the test suite. Whether nixpkgs ships a v2 `protoc-gen-connect-go` is unverified. (Task 1 ran it: two passes plus manual fixes for the `Subscribe` stream type, the registration in `server.go` and one test helper; nixpkgs has no v2 plugin, the flake builds it.)
3. **Initial-list behaviour on older API servers** (whether `resourceVersion="0"` lists are paginated, and WatchList server support) is unverified for the cluster versions we care about. Since the real-cluster findings the default is a `resourceVersion="0"` list, streamed whether or not the server paginates it, and WatchList is opt-in (section 5.5), so neither question decides memory or correctness any more.
4. **Serial decode in the reflector** dominates cold sync at 100k. If real clusters are slower than the synthetic numbers, progressive first paint becomes necessary rather than optional.
5. **WebKitGTK** was measured in task 2 (appendix, "WebKitGTK check"): animation frames stop completely while a window is hidden and resume at once when it is shown, timers drop to exactly 1 Hz without stopping, a visible but unfocused window is not throttled, and loopback WebSocket throughput is far above anything the Session needs. The ack design holds unchanged. What remains unmeasured: Wayland compositors (the run used X11 on Xvfb without a window manager) and occlusion by other windows.
6. **Scroll anchoring** is the least conventional part of the protocol and the most likely to feel wrong. It can be switched off (plain offsets) without changing the rest.
7. **Wasm call cost** per object is estimated, not measured.
8. **Breaking the plugin column contract** (`resource` → `{value, inputs}`) affects any plugin author who has shipped a list column.
9. **Memory numbers** come from a homogeneous synthetic pod; V8 numbers come from Node, not JavaScriptCore.
10. **`allMatching` bulk actions** have a large blast radius; the freeze-and-precondition design limits it but the UX needs care.

---

## 18. Questions for the owner

These change the design; I have not assumed answers.

**Answered by the owner on 2026-11-29:**

- **Question 1:** yes, migrate to connect-go v2. The owner agreed to the recommendation as asked (depend on `connect-bidi-web`, pinned exactly, behind one seam, with contract tests); vendoring a fork was not requested.
- **Question 2:** yes, change the plugin list column contract to `{value, inputs, ref, ctx}` with opt-in `needsObject`, now.
- **Question 3:** yes, plugin enrichers become asynchronous and write to `plugins.<name>`. This supersedes the earlier "chain in load order, last writer wins" rule for enricher field collisions.

**Defaults proposed to the owner on 2026-11-29 and accepted without change** (each can be revisited; build them as defaults, not as fixed constants where a setting is cheap):

- **Question 4:** the protocol and server must allow user-defined CEL columns and filters, but no UI for defining them is built yet.
- **Question 5:** 1 GiB default cache budget and a 2-minute keep-warm grace period, both configurable.
- **Question 6:** "select all" means every row matching the query, frozen at confirmation with UID preconditions. The bulk-size threshold for a second confirmation is still open.
- **Question 7:** anchored scrolling while rows churn.
- **Question 11:** strip Secret `data` and `stringData` values from the server cache.

**Assumed for tasks 6 to 8 while the owner was away (2026-11-29). NOT yet confirmed by the owner; build them so they are easy to change, and keep this list accurate:**

- **Question 8:** exports contain the real objects, without klados-injected fields.
- **Question 9:** the Related tab may start namespace-scoped watches for known child kinds on demand, bounded by a small cap and released with the tab.
- **Question 10:** frontend plugin `ctx.k8s.watch` delivers an initial snapshot and is capped at 2,000 objects.
- **Question 12:** no per-user identity in cache keys for `klados serve` (it is experimental and has no authentication); leave room to add one.
- **Rollout:** the new list engine and every consumer moved onto it stay behind the "new list engine" setting, off by default. The existing pipeline (`ResourceStore`, `internal/watcher`, the Hub's watch topics) is not removed or altered until the owner has tried the new path. Task 9 (topics onto the Session, deletion of the old path) is not started.
- **Setting persistence:** the setting is the config field `experimental.newListEngine` (JSON), so it survives the desktop app's random loopback port; cache budget and grace are `realtime.cacheBudgetBytes` and `realtime.graceSeconds`; user-defined columns are `realtime.userColumns`.

**Contract change approved for task 6 (found by task 4), done:** `Projector.Project(contextName, gvr, cols, obj)` and `OnReproject(fn func(contextName, gvr string, keys []ObjectKey))`, an empty context meaning every context. Task 6 also made one additive change without asking first, reported with it: `ListAccess.ClusterWideDenied` (section 19, "Task 6 as built").

**After the owner tried the new engine on real clusters (2026-11-29), measured with the section 21 debug log on a remote cluster:**

- Findings. The WatchList initial snapshot (`resourceVersion=""`, `NotOlderThan`) took 6 to 11 seconds before the server sent a byte, even for an empty kind, and its stream is not gzip-compressed: pods (678 items, 6 MB) took 14.7 s against 5.3 s on the old path. "No resources found" stayed on screen for 10 seconds while syncing. Rows moved under the cursor during loading (default sort is Age descending; 58 of 346 updates disturbed visible rows on the Secrets list). 1,159 Secrets were 63 MB (Helm releases) and took 52 s; the old path fails on them at its 30 s limit. The owner said memory use at 1M pods is acceptable.
- **Approved, step 1:** the initial snapshot comes from an ordinary list served from the API server's cache, gzip-compressed, followed by a watch from its resourceVersion, not from WatchList; the status display is corrected (syncing until the first load completes, the empty message only when live and empty, "unsupported" only once discovery has finished); loading is append-only (rows shown in arrival order, which is namespace then name, while the first load runs; the requested sort applied once when it completes; the row under the cursor pinned; real progress shown).
- **Decided for later steps, not started:** a per-kind load plan (ordered steps, each with an optional server-side filter and a fidelity of metadata-only or full). A "metadata first" setting (a metadata-only sweep of a kind, then a full sweep) with a global default and a per-cluster override; whether the second sweep runs is itself a setting that defaults to always. Secrets are the first intended user of load plans (non-Helm Secrets in full, Helm release Secrets as metadata only, so their payloads are not downloaded for the list); the owner proposed the split and has not yet confirmed the metadata-only variant.

1. **connect-go v2 and the dependency.** Migrating to connect-go v2 is required for any Connect bidi RPC over a WebSocket. Do you accept that? And do you prefer depending on `connect-bidi-web` pinned, or vendoring a fork into the repo from the start?
2. **Plugin list columns.** May plugin column components switch from receiving the full `resource` to `{value, inputs, ref, ctx}` with an opt-in `needsObject` for visible rows? This breaks existing plugin columns.
3. **Plugin enrichers.** Is it acceptable that they become asynchronous (their cells fill in after the row appears) and write to `plugins.<name>` instead of merging into the object?
4. **User customization.** Should users be able to define their own CEL columns (and CEL filters) in the UI, or only show, hide, reorder and resize? If only the latter, the runtime backfill machinery can wait.
5. **Memory and warmth.** Is a 1 GiB default cache budget right for the desktop, with rows-only mode beyond it? Is a 2-minute grace period plus LRU eviction the warm-cache policy you want?
6. **Select all.** Should "select all" mean all rows matching the query, frozen at confirmation with UID preconditions? What is the maximum bulk size without a second confirmation?
7. **Scrolling under churn.** Anchored (what you are reading stays put while rows are inserted above) or plain offset (the content shifts)?
8. **Export.** Should export contain the real objects without klados-injected fields? Today it includes enriched fields.
9. **Related tab.** May klados start namespace-scoped watches for the known child kinds on demand so the tab is complete, at the cost of extra watches?
10. **Frontend plugin `ctx.k8s.watch`.** Should it deliver an initial snapshot, and is a cap (proposed 2,000 objects) acceptable?
11. **Secrets in the cache.** OK to strip Secret `data` and `stringData` values from the cache (lists never show them; detail views fetch with `GetResource`)?
12. **`klados serve` and identities.** Is per-user authentication with impersonation on the roadmap? If yes, cache keys should include the identity from the start.

---

## 19. Implementation plan

Nine coarse tasks. The owner runs waves of about three parallel agents on disjoint files. Tasks 1 and 2 must come first and alone; after the proto and the Go interfaces in task 2 exist, tasks 3, 4 and 5 run in parallel, then 6, 7 and 8, then 9.

| # | Task | Files (disjoint per wave) | Depends on | Wave |
|---|---|---|---|---|
| 1 | **Migrate to connect-go v2.** Run the tool, regenerate stubs, fix the manual item, update `mise.toml` and `flake.nix` for the v2 generator, all tests green. | `go.mod`, `internal/server/*_handler.go`, `buf.gen.yaml`, `mise.toml`, `flake.nix` | none | 1 (alone) |
| 2 | **Contract and skeleton.** `realtime.proto` (complete messages from section 7), WebSocket mount behind the middleware via the connect-bidi-web seam, Session with `Hello`, heartbeat, credits and limits; frontend `RealtimeClient` with reconnect and callback isolation; Go interfaces for `Source`, `Store`, `View` so tasks 3 to 5 can work in parallel; contract tests; a quick WebKitGTK check. | `proto/klados/v1/realtime.proto`, `internal/realtime/session/`, `internal/realtime/api.go`, `internal/server/server.go` (mount only), `frontend/src/lib/realtime/client.ts` | 1 | 2 (alone) |
| 3 | **Sources, Stores, scope and object watches.** Reflector plus ListerWatcher wrapper (health, WatchList, paging fallback), ingest pipeline with worker pool and single committer, Record format and stripping, streamed snapshots, budget and rows-only mode, reference counts and grace, scope resolution (`AcquireScope`, `Coverage`, `ClusterInfo`), `Objects`, Helm virtual Source, QPS and burst settings; fake-ListerWatcher tests; passes `RunStoresConformance` and `RunObjectsConformance`. | `internal/realtime/source/`, `internal/realtime/store/`, `internal/helm/` (source adapter), `internal/cluster/manager.go` (QPS, `ClusterInfo`) | 2 | 3 |
| 4 | **Projection and Views.** cel-go compiler (free identifiers, `ext.Strings`, cost limits), Go enricher integration with the lock fix, cells, derived `sort:`/`cel:` cells and `Require`, `OnReproject`, descriptor `id`/`sortExpr`/`inputs`, filter, ordered index with incremental updates over a `Coverage`, windows with anchoring, facets, statuses; golden tests; passes `RunViewsConformance`. | `internal/realtime/projection/`, `internal/realtime/view/`, `internal/resource/descriptor.go`, `internal/resource/enricher.go`, `internal/resource/builtin.go` (column ids and new JSON cells) | 2 | 3 |
| 5 | **Frontend list on windows.** `ViewStore` on `WindowModel`, `ResourceList` and `DataTable` fed by windows with skeleton rows and anchoring, selection model, column store by id, status chip and stale dimming, SmartSearch with facets; built against a scripted fake transport; behind the "new list engine" setting. | `frontend/src/lib/realtime/view-store.svelte.ts`, `frontend/src/lib/components/ResourceList.svelte`, `DataTable`, `SmartSearch.svelte`, `frontend/src/lib/stores/selection.svelte.ts`, `columns.svelte.ts` | 2 | 3 |
| 6 | **Session wiring and load harness.** A real `Backend` (Views, Objects, a Hub `Topics` adapter) in `connectServer()`; Session tuning against real Stores and Views (the handlers exist since task 2); synthetic Source on the streaming `Sink`, `--fake-cluster` flag, load test and mise task. | `internal/realtime/session/` (handlers), `internal/realtime/synthetic/`, `cmd/` (flag), `mise.toml` (task) | 3, 4 | 4 |
| 7 | **Consumers and list features.** Switch `ResourceListPage` and `EventStreamPage`; drawer, detail page and terminal on `WatchObject`; events tab and banner on an `involvedObject.uid` Source; namespace dropdown; Related tab server query; bulk actions with freeze and UID preconditions; server-side export; saved filters. | `frontend/src/routes/`, `frontend/src/lib/components/panels/`, `BulkActionBar.svelte`, `frontend/src/lib/stores/cluster.svelte.ts`, `internal/realtime/related/`, `internal/services/` (bulk, export) | 5, 6 | 4 |
| 8 | **Plugins on the new path.** Per-plugin executor with deadlines, `WithCloseOnContextDone`, memory limits, breaker, latest-wins queue; namespaced enricher output and the `plugins` CEL variable; plugin column `inputs` and `needsObject` with `<svelte:boundary>`; `Store.Subscribe` for Wasm `k8s.watch`; capped object stream for frontend plugins; permission checks for enricher GVRs. | `internal/plugin/`, `frontend/src/lib/plugins/`, `sdk/` | 3, 4 (and 2 for the frontend half) | 4 |
| 9 | **Topics onto the Session and deletion.** `SubscribeTopics`, `Events.On` re-implemented on it, `Publish` restricted to `panel:`, then delete everything in section 12; update `CLAUDE.md`, `docs/ARCHITECTURE.md`, `docs/PLUGIN_ARCHITECTURE.md` and the proto comments. | `frontend/src/lib/transport/`, `internal/server/hub.go`, `internal/server/events_handler.go`, `internal/watcher/` (delete), docs | 6, 7, 8 | 5 |

Task 8 touches plugin code that task 4's enricher lock fix also touches (`internal/resource/enricher.go`). Task 4 owns that file; task 8 only consumes the new interface.

**Starting points (after task 2 and its review fixes).** Each brief below is what an agent needs besides this document. All new Go test packages need a `TestMain` calling `testenv.Main`; `pnpm test` needs the Go toolchain on `PATH` (the contract test builds `internal/realtime/transport/contractserver`).

- **Task 3, Sources and Stores** (`internal/realtime/store/`, `internal/realtime/source/`, `internal/helm/` adapter, `internal/cluster/manager.go` for QPS and for a `realtime.ClusterInfo` over discovery and permissions). Implement `realtime.Stores` (including `Lookup`, `Normalize` and the scope policy of `AcquireScope` with a live `Coverage`), `Store`, `Sink`, the reflector `Source` and the Helm virtual `Source`, and `realtime.Objects`. Rules to honour: the package comment of `internal/realtime/api.go`, the streaming `Sink`, the column-set protocol on `Projector`, `NextVersion` for every commit, budget and rows-only mode as `TOO_LARGE` and relist. Pass `realtimetest.RunStoresConformance` and `realtimetest.RunObjectsConformance` with a constructor that builds your Stores from `realtimetest.StoresDeps` (fake `ClusterInfo`, `Projector`, `Sources`, a short grace). Test against the scripted `realtimetest.Projector`, which itself passes `RunProjectorConformance`; do not depend on task 4. When task 4's Projector exists, `RunStoresConformanceWithProjector` runs the same suite against it.
- **Task 4, Projection and Views** (`internal/realtime/projection/`, `internal/realtime/view/`, `internal/resource/descriptor.go`, `enricher.go`, `builtin.go`). Implement `realtime.Projector` (columns and their `sort:` cells at ingest, aliased when there is no sortExpr; on-demand `cel:` and descriptor ids through `Require` with the rules on the interface; cost-limited CEL; `OnColumnsChanged` after the swap; `OnReproject`; user columns from server-side config) and `realtime.Views`/`View` (incremental ordered index over a `Coverage`, filter and sort by `realtime.CompareRecords` and `FilterTerm.Matches`, anchors, facets, statuses). Pass `realtimetest.RunProjectorConformance` with a `ProjectorHarness` for your Projector (knobs to change the column set, trigger a reprojection, and valid, invalid and over-cost CEL), and `realtimetest.RunViewsConformance`, which builds your Views over the reference `RefStores` and the fake Projector and checks anchored windows and `Get` under churn, that a blocked View subscriber never blocks its Store, and that View work never runs on the Store's committer. `RunStoresConformanceWithProjector` with the reference Stores is the end-to-end check of your Projector. Do not depend on task 3.
- **Task 5, Frontend list on windows** (`frontend/src/lib/realtime/view-store.svelte.ts` and the components). Build `ViewStore` on `RealtimeClient.openView` and keep its row state in `WindowModel` (`frontend/src/lib/realtime/window-model.ts`), which already implements the row cache, forgets, revisions and the anchor scroll correction and is checked against the real Go Session in `session.contract.ts`; call `model.reset()` from the view's `reset` handler and apply `scrollRows` to `scrollTop`. The anchor sent in `SetWindow` must be a loaded row, never a skeleton, or the correction has nothing to measure. `SYNCING` with a "computing N rows" message means derived cells are being built (a new CEL filter), not a cluster sync. Size overscan from `client.limits.maxWindowRows`. Unit-test with `__tests__/fake.ts` (`FakeServer`, `FakeScheduler`); for anchoring and churn, add cases to the contract suite against `contractserver` (`POST /rows?gvr=&n=&version=&insert=`).
- **Task 6, Session wiring and load harness.** The Session already implements views, watches, topics and requests; register a real `realtime.Backend` (task 4's Views, task 3's Objects, a Topics adapter over the Hub) in `Server.connectServer()`, tune `session.Config`, and build the synthetic `Source` against the streaming `Sink` and the `--fake-cluster` flag. The conformance suites are the regression net for the wired pieces.
- **Task 7, Consumers.** Export is not in the proto: the HTTP route carries the whole `ViewQuery` (the Welcome `session_id` is for debugging only). The events tab uses `ViewQuery.field_selector`; the Related tab uses `FIELD_OWNER_UID`; object watches pass the overview and action cell ids.
- **Task 8, Plugins.** Plugin cells are columns in the Projector's set; a plugin that needs redoing announces it through `Projector.OnReproject`; Wasm `k8s.watch` subscribes with `Store.Subscribe` under the package rules (one late callback after cancel is possible, so the executor checks its own closed flag). The frontend object stream is an additive message pair behind a `Welcome.features` entry.
- **Open notes for later tasks:** View indices are outside the cache budget; `Facets` scans the scope per request unless task 4 maintains counts. (Views have a grace period since task 6.)

**Task 6 as built.**

- **Wiring.** `server.Bootstrap` builds one `engine.Engine` (`internal/realtime/engine`: Projector, Stores, Views, Objects) over the Manager's `RealtimeInfo` and `RealtimeConnector`, with the Helm virtual Source, after every service has started, and `Deps.Shutdown` closes it first. Desktop and `klados serve` share it; every window's Session reaches it through `realtime.Backend`, with Topics from the Hub (`server.hubTopics`, delivery serialised per subscription). Columns come from the resource registry, which plugins register into, and user columns from config; `plugins:loaded` and `config:updated` re-read them (`Projector.Invalidate`) and apply the budget, on a goroutine of their own because `config:updated` is emitted under the config lock. `DrainService.OnChange` reprojects the node. Grace and budget come from config at start; the budget also follows later changes. The old list, watch and event path is unchanged.
- **Config.** `realtime.cacheBudgetBytes` (1 GiB when absent, negative disables), `realtime.graceSeconds` (120), `realtime.userColumns` (`{"<gvr>": [{"id", "name", "expr", "renderType", "sortExpr", "inputs", ...}]}`, the `resource.Column` fields) and `experimental.newListEngine` (false), read through `Config.RealtimeSettings` and `NewListEngine`, set with `ConfigService.SetNewListEngine` (new RPC); `GetConfig` returns them all.
- **Where the independently built pieces did not fit.**
  1. `Projector.Project` had no context, so the Drain column was always blank (the approved change, above).
  2. A new View reported `UNSPECIFIED` until its family's first build, and the Session forwarded it as the first `ViewStatus`; it now starts `SYNCING`.
  3. The reflector Source took a watch's 410 for a failure: `ERROR` and a warning on every routine relist. It reports `RELISTING`.
  4. The Views suite assumed the reference Stores: one batch per push (real Stores coalesce) and synchronous commits (its anchored-window check then read a Record deleted since its expectation and panicked). Both checks now hold for asynchronous Stores. With that, the suites pass on the real pairs (`internal/realtime/engine`): real Stores with the real Projector, real Views with and without a grace over real Stores, real Objects over real Stores.
  5. A Store that went rows-only never got its objects back, and a relist could not give them back anyway, because an unchanged resourceVersion skipped the recommit. Both fixed (below).
- **Integration tests** (`internal/realtime/engine/integration_test.go`) run the real reflector over a synthetic cluster through the real Session: adds, changes, deletes, recreation under a name; a pod deleted while the API server is down, with the watch history compacted past the deletion, gone after the relist (`TestPodDeletedWhileTheWatchIsDownDisappearsAfterTheRelist`); sort and filter changes; a namespace view on the warm cluster-wide Store without a new list; a forbidden kind; two windows on one view; a window that stops acking; reconnect; an object watch across recreation.
- **The three handed-over items.** (a) Restricted users: the kube-system rules review can prove there is no cluster-wide list permission but cannot name every permitted namespace, so the answer cannot be `Known`. `ListAccess` gained `ClusterWideDenied` (additive), set by `RealtimeInfo` when a complete review has no list rule for the kind, and the Stores then start where the 403 would have left them; `PermissionSet` keeps the review's `Incomplete` flag, which voids the proof. (b) Rows-only recovery: when the free budget holds half again what a Store dropped, it leaves rows-only mode and relists, and the relist recommits Records that lack their objects. (c) Views keep an unused View, its index, family and Store references for `view.Options.Grace` (30 s in the app), timers compared by identity.
- **Fake cluster.** `klados --fake-cluster pods=100000,churn=1000` (desktop) or `klados serve --fake-cluster ...`. Keys: `pods` (required), `deployments`, `configmaps`, `events`, `nodes`, `namespaces`, `churn` (changes per second), `history`, and, to reproduce a slow remote API server, `ttfb_ms` (delay before the first byte of every request that needs a fresh read: a list with `resourceVersion=""` or a WatchList watch; a `resourceVersion="0"` list, served from the watch cache, is not delayed) and `bytes_per_s` (throttle on every response body, after compression), and `link_bytes_per_s` (one link every response body shares, chunk by chunk, so a small request made during a big download waits for its share, as on a remote cluster; section 9.2). Like an API server, the fake serves WatchList, ignores the limit of a `resourceVersion="0"` list (the whole collection in one response, rendered as it is written) and gzip-compresses list responses above 128 KB. The only context is `FAKE-synthetic-cluster`; config and session state live in a temporary directory removed on exit, with the new list engine on; the user's kubeconfigs and settings are never read. A warning is logged at start, the desktop title says FAKE CLUSTER and the server version is `v1.35.0-klados-synthetic`. It is a flag only, never config or environment.
- **Load test** (`mise run load:realtime`, about 3 minutes; 12-core Ryzen 7600X; the synthetic pod is 7,645 bytes, 5,205 without managedFields, against the appendix's 7,888 and 4,821). The cluster is read over HTTP by the real REST client, so cold sync and churn CPU include the fake API server rendering JSON in the same process; the Session runs in process, without the WebSocket.

  | | 100k pods | 1M pods, rows-only (2 GiB budget) | Design |
  |---|---:|---:|---|
  | Heap per object, end to end | 7,274 B | 1,764 B | 5,766 B default, 878 B rows-only |
  | Store estimate per object | 6,870 B | 1,658 B | |
  | Cold sync to LIVE | 4.9 s (first rows 0.05 s) | 58 s | 7 to 10 s; 70 to 100 s |
  | Cold sync CPU per object | 248 µs | 366 µs | |
  | CPU per change, steady churn at 1,075/s | 549 µs (0.59 cores) | 573 µs (0.62 cores) | about 140 µs |
  | Change at the source to WindowState, p50 / p99 | 50 / 54 ms | 50 / 52 ms | p99 under 200 ms |
  | A window that stops acking | 51 data messages (one credit), heap flat, other window's p99 55 ms | 55, flat, 51 ms | |

  Under the default 1 GiB budget 1M pods switch to rows-only at about 156k and are refused as `TOO_LARGE` after 38 s, when rows-only passes 1 GiB too: the design's 0.9 GB for 1M rows-only does not hold, because a Record costs about 1.7 KB, twice the 878 B estimated. The extra is the kind's real cell set (14 cells for pods, three of them structured: containers, health, controller; the estimate assumed 10 scalars) and the retained labels and annotations, plus about 100 bytes of View index and interning. Churn costs four times the estimate, and where it goes is the watch decode: client-go decodes every watch event three to four times over (the streaming frame, the WatchEvent envelope, the kind sniff, the object), 59 % of churn CPU, about 265 µs per event on the reflector's single goroutine; the Store's own work (strip, re-marshal the stripped object, enrichers, CEL) is about 70 µs, Views about 7 µs. A one-pass, parallel watch frame decoder in `source.RESTAPI`, like `DecodeList` for lists, was the fix (integration pass, below). Latency is the Session tick: under continuous churn the 50 ms tick is never idle.

**Task 6, integration pass** (after tasks 7 and 8 merged):

- **The flaky churn case** of the Views suite on the real pairs failed about once in 30 to 100 runs under CPU load. Every instrumented failure had the same shape: the Store committed a batch after the final "settled" check, between the test reading the Store and reading the View; the View had already applied it, and 50 ms later, with no further commits, window, total and `Get` matched the Store exactly. The product state was correct; the test compared two moments. The suite now pushes a status after the churn and waits for it, which needs a rule the Stores already kept and the contract now states: `Sink.SetStatus` is reported only once every Sink call before it is committed (with a Stores suite case).
- **A real bug the same loop found:** after a permissions refresh forgot a cluster-wide 403 mark, a Source restarted on the same, still FORBIDDEN, Store that refused again at once changed no state, so nothing marked the scope again and the View sat on an empty cluster-wide Store. A FORBIDDEN status now always reaches the scope logic (Stores suite case; fails one run in three without the fix). The reflector reports SYNCING first, which hid it.
- **A Session bug:** a `SubError` queued while flushing data (a stream past its cap, a view out of row ids) waited for the next flush, which may never come. Control messages queued during the data phase go out in the same flush.
- **Watch decoding:** `RESTAPI.Watch` reads the stream itself (one validating scan splits the frames, each frame is decoded once on worker goroutines, events leave in order) and yields the same events as client-go's decoder for the same bytes, including bookmarks and errors (test). One watch over HTTP: 4,500 events per second with client-go's decoder, 27,000 with this one (`BenchmarkWatchDecode`, 7.6 KB pods). In the load test the serial part of a watch event went from about 265 to about 57 µs and the whole decode from about 265 to about 160 µs of CPU; the change rate of section 14.2's event flood is now within one watch's reach. Remaining per change, measured on a shared, loaded machine: about 320 to 430 µs in all, of which decode about 160, the Store's strip, re-marshal and projection about 85 (re-marshalling the stripped object alone about 46), GC most of the rest; still above the 140 µs estimated, which assumed a 68 µs decode.
- **Plugins:** the engine's descriptors come from `PluginService.MergeDescriptor`, the Projector and Stores are wrapped with the plugin Enrichment (`engine.Config.WrapProjector`, `WrapStores`), and the engine is built before the plugins load and handed to `SetRealtime`. Plugin reprojections are announced for every context (`""`), which is what the empty context means. One enriching plugin (the test guest, about 2 ms per pod here) in the 100k load test: cold sync 5.7 s against 5 to 8 s without it on the same loaded machine, change-to-window p99 52 ms against 57 ms, and the plugin works through the pods in the background at about 490 per second (a 100k backfill takes about 3.5 minutes) on its own executor, about one core.
- **Object streams** for frontend plugins' `ctx.k8s.watch` ride the Session behind `Welcome.features` "object_stream": `WatchObjects` (15), `UnwatchObjects` (16), `ObjectEvents` (14; 13 is `TopicsSubscribed`), data credit class, `SubKind` `OBJECT_STREAM`, `Limits.max_object_streams` (16) and `max_object_stream_objects` (2,000). The plugin service checks the plugin's `watch` permission server-side; the plugin name comes from the page, which runs every frontend plugin in one origin, so it identifies, it does not authenticate. `RealtimeClient.watchObjects` is the client side (contract case against the real transport); the frontend plugin SDK still uses the old snapshot-and-watch until it calls it.
- **Routes:** `GET /download/view`, `POST /save/view` (desktop only) and `POST /bulk/{op}` are registered behind the middleware; bulk is refused in read-only mode and carries UID preconditions (delete precondition, `metadata.uid` in the merge patch), so a request can only touch the object with the UID it names.
- **Contract server** serves real object watches (`store.Objects` over real Stores, scripted Sources), and the contract test drives `ObjectStore` through them.
- `ListAccess.ClusterWideDenied` is covered by the Stores suite (both implementations) and was accepted by the coordinator as an additive change.

---

## 20. Appendix: how the numbers were measured

Everything ran in a scratch directory outside the repository; nothing was added to the repo.

- **Object.** A Deployment-owned pod built from a JSON template (2 containers with env, probes and resources, a projected service-account volume, anti-affinity, 2 tolerations, 5 conditions, 2 container statuses, 3 `managedFields` entries totalling about 3 KB), with unique name, UID, namespace (40 namespaces), node and IP per object. 7,888 bytes of JSON on average, 4,821 bytes after stripping `managedFields`.
- **Memory.** One process per form, `runtime.GC()` twice before and after building 100,000 objects, difference of `HeapAlloc`. The "row" form holds UID, namespace, name, a parsed resource version, a label map and 10 typed cells, with repeated strings (namespaces, nodes, label keys and values, status values) interned. The pod enricher is an equivalent of `internal/resource/enrichers/pod.go` (same slice walks and writes; status precedence simplified).
- **WebKitGTK check (task 2).** WebKitGTK 2.52.1 (webkit2gtk-4.1, GTK 3.24.51), a GTK harness on a private Xvfb display with a scrubbed environment and a private D-Bus, loading a page that bundles the real `RealtimeClient` and transport against the real Go Session (`transport.Mount`, a scripted View of 500 rows of about 450 bytes each, replaced every 5 ms). Phases: 10 s visible, 10 s visible with focus moved to another window (`document.hasFocus()` false), 360 s hidden (`gtk_widget_hide`, `visibilityState` hidden; under an X11 window manager a minimised window is unmapped the same way), 10 s shown again.

  | | Visible | Unfocused | Hidden (360 s) | Shown again |
  |---|---:|---:|---:|---:|
  | `requestAnimationFrame` callbacks per second | 62 | 54 to 62 | 0 | 50 to 62 |
  | `setInterval(100 ms)` ticks per second | 9.6 | 9.2 | 1.0 (steady 1,000 ms gaps for all 6 minutes) | 9 |
  | `WindowState`s received per second (rAF acks, 1 MiB credit) | 145 to 167 | 144 to 166 | 1 in total, then none | 133 to 166 |
  | Session state | live | live | live throughout (Pongs kept it past the 45 s server timeout) | live |

  Raw WebSocket throughput on loopback, server to page: 64 KiB messages at 1.17 to 1.21 GB/s (17,800 to 18,400 messages/s); 1 KiB messages at 228 to 470 MB/s (222,000 to 459,000 messages/s). Through the whole Session stack (protobuf decode, dispatch, plus a re-encode the probe did to count bytes) the page applied about 38 MB/s of 228 KB `WindowState`s. A list needs one window of about 20 KB per 50 ms tick, about 0.4 MB/s. Conclusions: acking from animation frames does what section 7.5 wants under WebKitGTK (a hidden pop-out takes one credit's worth of view data, then only heartbeats, and catches up with one fresh state per view when shown); the client's timer-based heartbeat check still runs while hidden, at 1 s granularity; answering `Ping` from the message handler keeps hidden Sessions alive. The probe lived in a scratch directory and is not in the repository.
- **CPU.** Wall-clock timing of loops over 100,000 objects on a 12-core machine, single goroutine unless stated. The two decode figures (68 µs and 103 µs) come from an isolated loop over one object and from decoding while retaining all 100k decoded objects (GC pressure). cel-go programs compiled once with `cel.OptOptimize`, evaluated with a map activation of `metadata`, `spec` and `status`.
- **Sorting.** `slices.SortFunc` over 100,000 row pointers with a UID tie-break; incremental update is binary-search delete plus binary-search insert on the sorted slice, averaged over 10,000 updates.
- **Webview stand-in.** Node 25.8.1 (V8) with `--expose-gc`: `JSON.parse` of the stripped list as Go marshalled it, heap difference after GC, then the equivalent of today's per-batch Map rebuild and a dot-path sort. Not JavaScriptCore, and no Svelte proxies.
- **CEL compatibility check.** cel-go v0.27.0 with `ext.Strings()`, free identifiers collected with `ast.PreOrderVisit`, declared as `dyn`, bound to the object's top-level fields; cost limit 10,000.
- **connect-bidi-web.** Cloned at commit `32c8b96` (2026-08-11); `go build ./...` and `go test ./connectwebsocket/ ./internal/...` pass at its pinned connect-go v2 pseudo-version and after `go get connectrpc.com/connect/v2@v2.0.2`.
- **Migration tool.** `connectrpc.com/connect/v2/cmd/connect-go-v2-migrate@v1.0.0`, dry run on a copy of this tree with generated stubs: 15 rewrites ready, 1 manual item, 2 files deferred until stubs are regenerated.

---

## 21. Debug logging

Run with `KLADOS_LOG_LEVEL=debug`. Every line the engine adds is a debug line whose message starts with `rt.` (frontend lines arrive as `[klados] rt.fe.…` with `source=frontend`); at debug level the timestamp has milliseconds. Durations are numbers in milliseconds (`*_ms`, rounded to 0.01), sizes are bytes. Below debug level nothing is measured: components check the level once when they are built and keep no timers, counters or strings. Nothing is logged per object; lines are per page, per batch or per second. Secret values, tokens, kubeconfigs and headers are never logged; object names and namespaces are.

**Following one list.** `session` and `view` (the client's view id) are on every Session and frontend line, and on the view and scope lines logged while the view is opened. `rt.view.acquire` names the family (`fam`), `rt.view.bind` and `rt.scope.resolve` name its Stores (`stores=[context/gvr/namespace]`, `*` for all namespaces), and every Store and Source line carries `store=` with that key. `rev` is the query revision: an `UpdateView` starts a new timeline with `since_open_ms` from 0.

**Times summed over goroutines are CPU time**, not wall time: `decode_ms` (up to 4 decode workers), and `prep_ms`, `project_ms`, `enrich_ms`, `cells_ms` (one ingest worker per core, up to 8). Compare them with `total_ms` to see what bounds a load.

### Source (`store=`)

| Line | When | Keys |
|---|---|---|
| `rt.source.run`, `rt.source.stop` | Source starts, stops | `watchlist` (WatchList allowed), `page_size` |
| `rt.source.cycle` | each list-and-watch cycle starts | `cycle`, `reason`: `start`, `expired` (410), `retry`, `retry_after_error`, `connection_changed`, `connection_changed_after_forbidden`/`_unsupported`, `poll` |
| `rt.source.cycle.end` | a cycle ended | `duration_ms`, `error`, `poll_only`, `connection_changed`, `cancelled` |
| `rt.source.snapshot.start` | a snapshot (initial list or relist) opens | `strategy`: `list` (LIST: the default; one response from the watch cache, or pages from etcd), `watchlist` (watch with sendInitialEvents, only with `realtime.watchList`), `poll`; `rv` it starts from (`0` = watch cache, `""` = consistent read), `rv_match`, `limit` (page size asked for; a cache-served `0` list ignores it) |
| `rt.source.page` | one LIST response | `page`, `items`, `bytes` (body after decompression), `wire_bytes` (body as it crossed the network), `gzip` (the server compressed it), `ttfb_ms` (to headers), `read_ms` (blocked on the network), `split_ms` (scanning the body into items, one goroutine, reads excluded), `decode_ms` (item decode, CPU over workers), `sink_ms` (blocked handing objects to the Store: backpressure), `ratelimit_ms` (client-side rate limiter), `total_ms`, `continue` (a continue token followed), `remaining` (server's remainingItemCount, `-1` when not sent), `rv`, `first`/`last` (namespace/name of the first and last object in arrival order), `inversions` (objects that arrived before their predecessor in namespace-then-name order, across pages too) |
| `rt.source.stream` | every 1000 objects of a watchlist snapshot, and its end | `items`, `first`, `last`, `inversions`, `snapshot_items`, `elapsed_ms` |
| `rt.source.synced` | the reflector's Replace: the snapshot is complete | totals of the pages above (`decode_ms` here includes `split_ms`), `wire_bytes`, `gzipped` (requests whose response was compressed), `requests`, `total_ms` from snapshot start, `inversions` over the whole snapshot |
| `rt.source.watch.start` | a watch opened | `watch` (counter), `kind`: `watchlist`, `resume` (from a resourceVersion), `fresh`; `rv`, `timeout_s`, `bookmarks`, `ttfb_ms`, `ratelimit_ms` |
| `rt.source.watch.fail` | a watch request failed (a server without WatchList shows here, then a `list` snapshot follows) | `rv`, `watchlist`, `error` |
| `rt.source.watch.error` | an ERROR event on a watch | `code` (reason), `expired` (410/expired), `error` |
| `rt.source.watch.end` | a watch ended | `reason`: `closed` (server or network) or `stopped` (we stopped it); `duration_ms`, `bytes`, event counts `added`/`modified`/`deleted`/`bookmarks`/`errors`, `last_rv`, `decode_ms` |
| `rt.source.backoff` | after waiting between cycles | `delay_ms` planned, `waited_ms`, `woke` (`timer`, `connection_changed`), `reason`, `error` |
| `rt.source.wait` | stopped retrying until the connection changes | `state` (`FORBIDDEN`, `UNSUPPORTED`) |

### Store and scope

| Line | When | Keys |
|---|---|---|
| `rt.scope.resolve` | a scope is resolved into Stores (on open, after a 403, after a discovery or permissions refresh) | `cov` (id), `trigger` (`acquire`, `forbidden`, `cluster_info_changed`), the scope, `why` (`cluster_scoped`, `all_namespaces_cluster_wide`, `all_namespaces_access_unknown`, `all_namespaces_one_by_one`, `selected_namespaces`, `namespaces_over_limit_cluster_wide`, `warm_cluster_wide_store`, `no_permitted_namespace`, `discovery_pending`, `not_in_discovery`), `stores`, `filter` (namespaces filtered in the View), `partial`, `state`/`message` (a status instead of Stores, `SYNCING Waiting for API discovery` while discovery of the context has not finished, `UNSUPPORTED unknown resource …` once it has finished without the kind), `changed`, `resolve_ms` |
| `rt.store.acquire` | a reference is taken | `refs` after, `fresh` (new Store), `warm` (reused from its grace period), `idle_ms`, `state`, `records` |
| `rt.store.release` | a reference is dropped | `refs` after, `grace_s` |
| `rt.store.expire`, `rt.store.evict` | grace ended (`reason=single_object`: a single-object Store, stopped with its last reference); evicted past `max_idle` warm Stores | `idle_ms`; `reason` |
| `rt.store.shutdown` | Store stopped | `records`, `bytes`, `lifetime_ms` |
| `rt.store.status` | every status the Store publishes (SYNCING progress at most once a second, and once per page of a paged list) | `from`, `to`, `message`, `synced`, `loaded`, `expected` (`Status.Loaded`/`Expected`, 0 = unknown), `records`, `in_state_ms` |
| `rt.store.ingest` | per second or per 4096 jobs while ingesting, and at a snapshot's end | committer `passes`, `jobs`, `upserts`, `deletes`, `unchanged` (same resourceVersion, not recommitted), `changes` committed; worker `objects`, `bytes` (stored JSON), `prep_ms` (strip and serialise), `project_ms` (whole projection incl. plugin layer), `enrich_ms` (Go enrichers), `cells_ms` (expressions); committer `recompute_ms` (column-set catch-up), `commit_ms` (under the index lock), `dispatch_wait_ms` (waiting for listeners: slow Views); `secret_values` (Secret data/stringData values blanked, a count), `records`, `snapshot` (inside an open snapshot), `interval_ms` |
| `rt.proj.missing` | with an ingest line, per cell id whose expression found no value | `cell`, `count` (objects), `example` (namespace/name of one), `error` |
| `rt.store.synced` | a snapshot is committed: every object is in the index | the ingest totals of the snapshot, `removed` (deleted by the diff), `unchanged` (incl. relisted objects not even queued), `first_commit_ms` (snapshot start to the first committed record), `total_ms` |
| `rt.store.budget` | each memory budget decision | `action`: `evict`, `rows_only`, `refuse`, `restore_objects`, `retry_refused`; `bytes`, `object_bytes`, `used`, `limit` |
| `rt.load` | **one line per completed load, to read at a glance** | `kind`, `context`, `scope`, `strategy`, `items` received, `records` kept, `bytes` received, `wire_bytes`, `gzipped`, `total_ms` (wall, snapshot start to committed), `network_ms` (TTFB plus body reads), `decode_ms` (CPU), `enrich_project_ms` (CPU), `commit_ms`, `sink_wait_ms`, `first_commit_ms`, `requests`, `store` |

### Object watches (`object=` context/gvr/namespace/name, `session=`)

| Line | When | Keys |
|---|---|---|
| `rt.objects.watch` | an object watch opens (section 9.2) | `need` (`full`, `none`), `covering` (the covering Store's key, empty when none exists), `covering_state`, `covering_has_object`, `dedicated` (the single-object Store's key, empty when none), `why`: `covering_has_object` (served from the list's Store, nothing started), `covering_without_object` (its load is done: missing, or its state), `covering_loading_without_object`, `covering_below_need` (rows-only), `no_covering_store` (dedicated Store started), `watch_ms` |
| `rt.objects.dedicated` | the dedicated Store is acquired or released later | `action` (`acquire`, `release`), `why` (the reasons above, `dedicated_ahead`; on release `covering_has_object`, `covering_loaded_without_object`), `store`, `since_watch_ms`, `held_ms` |
| `rt.objects.covering.drop` | the covering Store turned `FORBIDDEN` or `TOO_LARGE` | `store`, `state` |
| `rt.objects.unwatch` | the watch closed | `open_ms`, `dedicated_acquired` (count), `dedicated_ms` (time a dedicated Store was held) |

With these, the owner's sequence reads as one `rt.objects.watch … why=covering_has_object dedicated=""` line where before there were `rt.store.acquire`, `rt.source.snapshot.start` and `rt.load` lines for a `…?metadata.name=…` Store.

### Views (`fam=`)

| Line | When | Keys |
|---|---|---|
| `rt.view.family` | a family (scope and sort) is created | scope, `sort`, `descending`, `sort_cell` |
| `rt.view.acquire` | a Session takes a View | `member` (normalised filter), `new_member`, `warm` (was in its grace), `refs`, `family_refs`, `built`, `state` |
| `rt.view.release`, `rt.view.drop`, `rt.view.family.close` | references dropped, member dropped, family closed | `refs`, `family_closed` |
| `rt.view.bind` | the family (re)subscribes to its Stores | `rebind`, `stores`, `records` in the snapshot, `cov_filter`, `cov_state`, `partial`, `subscribe_ms` |
| `rt.view.rebuild` | a full rebuild (`cause`: `bind`, `bulk` burst, `settle`: the first load completed and the sort is applied, section 6.8) | `rows`, `members`, `facets`, `provisional` (arrival order that differs from the sort), `settled`, `sort_pending`, `collect_ms`, `sort_ms`, `filter_ms` (every member's filter), `facets_ms`, `total_ms` |
| `rt.view.member.build` | a new filter on an existing family (typing in search) | `rows`, `scanned`, `from_base`, `cel_pending`, `build_ms` |
| `rt.view.steps` | per second while changes arrive | `steps`, `batches`, `changes`, `applied` (one by one), `bulk_rebuilds`, `recounts`, `apply_ms`, `bulk_ms`, `build_members_ms`, `publish_ms`, `step_ms`, `notified` (members told), `rows` |
| `rt.view.resync` | queued changes overflowed; full re-read | `reason` |
| `rt.view.facets` | a facets request | `requests`, `computed` (tables built now), `facets_ms` |

A sort change is a new family (`rt.view.family`, `rt.view.bind`, `rt.view.rebuild`); a filter change is `rt.view.member.build`.

### Session (`session=`, `view=`)

| Line | When | Keys |
|---|---|---|
| `rt.session.open`, `rt.session.close` | Session after Welcome; Session ended | `label`, `credit`, `peer`, `hello_ms`; `duration_ms`, `views_opened`, `data_msgs`, `data_bytes`, `control_msgs`, `stalls`, `stall_ms`, `error` |
| `rt.session.view.open`, `rt.session.view.update` | OpenView, UpdateView | `rev`, `context`, `gvr`, `namespaces`, `field_selector`, `sort`, `descending`, `terms` (`name:x`, `-label:k=v`), `cel`, `columns`, window `offset`/`limit`/`anchored`, `acquire_ms` |
| `rt.session.view.refused` | OpenView failed | `error` |
| `rt.session.view.status` | each ViewStatus sent (`LIVE`, `PARTIAL`, `POLLING` only after the WindowState read after them) | `state`, `message`, `synced`, `progress_only`, `since_open_ms` |
| `rt.session.view.first_window`, `rt.session.view.first_rows` | first WindowState of the revision; first with a non-zero total | `total`, `rows`, `offset`, `state` (last status sent), `since_open_ms` |
| `rt.session.view.live` | first LIVE (or PARTIAL, POLLING) of the revision | `since_open_ms`, `first_window_ms`, `first_rows_ms` (`-1` = not yet), and the totals below |
| `rt.session.view.close` | view closed (also at Session end) | `open_ms`, `live`, `live_ms`, totals |
| `rt.session.credit` | at most once a second after stalls | `stalls` (flushes stopped by credit), `stall_ms`, `stall_max_ms`, `in_flight_bytes`, `credit` |
| `rt.session.heartbeat.miss`, `rt.session.heartbeat.timeout` | a ping interval without client messages; the Session ends | `silent_ms` |
| `rt.session.topic.overflow` | a topic subscription overflowed (events dropped) | `sub` |

View totals: `marks` (change notifications), `set_windows`, `windows` sent, `unchanged` (computed, nothing visible changed: coalesced), `rows_sent`, `bytes`, `reads`/`read_ms`/`read_max_ms` (View.Window calls), `waits`/`wait_ms`/`wait_max_ms` (from a change to its WindowState leaving: tick coalescing plus waiting for credit), `statuses`, `progress_statuses`.

### Frontend (`source=frontend`, `session`, `view`, `rev`, `context`, `gvr`, `namespaces`, `since_open_ms` on the page's clock)

Sent only when Welcome lists the feature `debug_log`, which the server adds while it logs at debug level.

| Line | When | Keys |
|---|---|---|
| `rt.fe.session.welcome`, `rt.fe.session.end`, `rt.fe.session.reconnect` | Session reached Welcome; ended; reconnecting | `connect_ms`, `subscriptions`; `was_live`, `code`, `error`, `duration_ms`; `attempt`, `delay_ms` |
| `rt.fe.view.first_window` | first WindowState applied | `total` |
| `rt.fe.view.first_rows` | first rows on screen | `applied_ms`, `painted_ms` (after the next animation frame) |
| `rt.fe.view.display` | what the list draws changed (`ViewStore.body` and `shownStatus`, after the settle delay of section 10.3) | `shown`: `status` (a blocking status such as Unsupported or Forbidden, text in `label`/`message`), `skeleton`, `empty` (the "No resources found" text), `rows`; `label` (status chip), `message`, `phase`, `prev`, `prev_visible_ms` (how long the previous display was on screen) |
| `rt.fe.view.live` | first live phase of the revision | `phase`, totals |
| `rt.fe.view.end` | view closed or its query changed | `reason`, `live_ms`, totals |
| `rt.fe.detail.shown` | a drawer or detail page first painted after the click (section 9.2) | `context`, `gvr`, `namespace`, `name`, `from` (`row`: a row handed over what it shows; `link`), `preview` (painted with the row's data while the object is still on its way), `shown_ms` (click to the frame after the drawer mounted) |
| `rt.fe.detail.complete` | the object itself is shown | `complete_ms` (click to the object), `fidelity` (`full`, `metadata`, `none`), `redacted` (fields whose values the cache blanks), `phase` |
| `rt.fe.detail.end` | the drawer closed, moved to another object, or found none | `reason` (`closed`, `replaced`, `missing`, `failed`, `destroyed`), `open_ms`, `completed`, `complete_ms` (`-1` = never) |

Frontend totals: `first_window_ms`, `first_rows_ms`, `painted_ms`, `updates`, `loading_updates` and `loading_disturbed` (applied windows before live, and those that moved visible rows), `disturbed`, `inserted_above`, `moved`, `replaced`, `resorts` and `resort_moved` (the one window that applied the requested sort at the end of a load, and the visible rows it moved; not counted as disturbances), `displays`. Measured against a slow load: before step 1, `loading_updates=346 loading_disturbed=58 moved=1202 inserted_above=101` (Secrets on a remote cluster) and `shown=empty … prev_visible_ms=10043` while syncing; with step 1 a load is append-only, so `loading_disturbed`, `inserted_above` and `moved` are 0, `resorts` is at most 1 and no `shown=empty` precedes live (`e2e/browser.mjs`, group `slow`, checks this against the fake cluster's `ttfb_ms` and `bytes_per_s`). On a throttled fake cluster (1,500 pods sorted by Age descending, 2 s to first byte, 150 kB/s, through a local stand-in for those keys over the old WatchList snapshot), the same browser checks measured before step 1 `loading_updates=1501 loading_disturbed=1498 inserted_above=1498 moved=32725` and "No resources found" drawn 13 ms after opening while syncing; after it `loading_updates=1503 loading_disturbed=0 inserted_above=0 moved=0 resorts=1` with the hovered row in place, and no empty or unsupported state drawn. With the fake cluster's own keys and the gzip-compressed cache-served list (`pods=1500,ttfb_ms=2000,bytes_per_s=20000`, the group's spec): `loading_updates=480 loading_disturbed=0 inserted_above=0 moved=0 resorts=1`, first rows after 0.2 s. The fake lists pods in index order, not namespace then name; append-only loading follows arrival, whatever its order, so the checks hold either way.

Frontend totals: `updates` (WindowStates applied), `loading_updates` (before live), `disturbed`/`loading_disturbed` (updates that changed the visible rows' positions), `inserted_above` (new rows that landed above or between rows that stayed on screen), `moved` (rows that stayed on screen at a different position), `replaced` (updates after which none of the rows on screen before was still on screen), `displays`, and the milestones `first_window_ms`, `first_rows_ms`, `painted_ms` (`-1` = not reached).
