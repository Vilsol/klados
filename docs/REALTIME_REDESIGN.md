# Realtime list and watch redesign

Status: accepted (section 18). Tasks 1 to 6 are implemented, and since stage D of `docs/DEFAULT_ENGINE_PLAN.md` (2026-12-14) this engine is the only list pipeline: the Session protocol is normative in `proto/klados/v1/realtime.proto` (section 7.8 lists where it departs from the sketch below), and the server runs the real engine behind it (section 19, "Task 6 as built").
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
22. [Load plans: metadata first, Secrets without Helm payloads](#22-load-plans-metadata-first-secrets-without-helm-payloads) (step 2, built)

---

## 1. The problem

### 1.1 How a list worked before this design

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

Files at the time (the watcher, `ResourceStore` and `ResourceList.svelte` were deleted in stage D, 2026-12-14): `internal/watcher/manager.go`, `internal/server/hub.go`, `internal/server/events_handler.go`, `frontend/src/lib/transport/wails-runtime.ts`, `frontend/src/lib/stores/resource.svelte.ts`, `frontend/src/lib/components/ResourceList.svelte`.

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

- **Per-object cost estimate** = Record overhead + cells + stored object bytes (packed, section 5.3, without their dictionaries: at most a sixty-fourth of an object each when they are made). The Store tracks the sum exactly (lengths of byte slices plus a fixed per-cell estimate).
- **Global cache budget: 1 GiB** across all Stores of all clusters. 1 GiB holds roughly 180k pods in the default form, or 1.2M in rows-only form.
- When a new or growing Store would exceed the budget: first evict Stores that have no subscribers (least recently used first), then switch the largest Stores to **rows-only mode** (drop stored object bytes; the drawer and detail page fall back to `GetResource`; adding a new column then needs a relist, see section 6.3). If still over budget, refuse new Stores with a `RESOURCE_EXHAUSTED` view status that the list shows as "Too large to cache; narrow the namespace selection".
- Views add 8 bytes per matching row per sort index. Ten open sorted views over 100k rows is 8 MB.

### 3.4 As measured: the page of a cluster (2026-12-24)

`mise run load:cluster` (`TestClusterPage`): the whole of klados over two clusters of 100,000 pods of 7.6 KB, 20,000 objects of a CRD, 5,000 deployments, 5,000 events and 2,000 nodes, over TLS and HTTP/2 with gzip, each fake API server in a process of its own, klados on two cores. "Before" is the engine that kept the stripped JSON as it was and read it with util/json. The machine was busy, so the times are of two runs each in turns or of its quietest hour; allocations and bytes do not depend on that.

| Step | | Before | Now |
|---|---|---:|---:|
| First page complete, from the connect | time, quiet machine | 18.6 s | 8.5 s |
| | CPU, quiet machine | 33.2 s | 15.8 s |
| | allocated | 11.9 GB, 185M objects | 4.6 GB, 48M objects |
| | live heap; memory of the process, at most | 772 MB; 1,787 MB | 245 MB; 749 MB |
| 100 changes a second for 10 s | CPU; allocated | 0.55 s; 141 MB | 0.44 s; 68 MB |
| Another sort; a name filter; two facets | time | 0.18 s; 0.01 s; 0.03 s | the same |
| A CEL filter over a new expression | time, quiet machine; allocated | 7.3 s; 5.8 GB | 5.5 s; 4.1 GB |
| The page of a second cluster beside it | time, quiet machine | 21.6 s | 9.2 s |
| | live heap; memory, at most | 979 MB; 3,245 MB | 506 MB; 1,430 MB |
| | the first cluster's pods | lost their objects (rows-only) | keep them |
| Back to the first cluster | time | at once | at once |
| Its page again, 90 s after it was left for a list | CPU | 1.05 s | 1.01 s |
| Both left | memory back at | 159 MB after 272 s | 91 MB after 165 s |

What made the difference, largest first: objects packed against one another (section 5.3), one reader and writer for objects (`internal/realtime/objectjson`) that leaves out `managedFields` while it reads, pod enrichers that look at the object and not at copies of it, and a collection when a large Store goes (section 5.4). `TestFootprintOfAPod` holds the result: 1.6 KB kept and 44 KB allocated for a pod, from 6.9 KB and 116 KB.

Of the 245 MB, cells are 60 MB (19 a pod, 32 bytes each), packed objects 50 MB, the texts of JSON cells 30 MB, Records 22 MB, and what klados needs without any cluster 20 MB.

**Not built**, because each changes more than the engine's inside. Only the first is measured, the other gains are estimates:

- **Collect garbage earlier** (`debug.SetGCPercent(50)` at the start). Measured on 25 December 2026 with a process of its own for the fake cluster, pods of varied shape (up to 40 more variables, 12 more annotations and 4 more containers each), lists of pods, deployments, nodes and events, then 200 changes a second for 25 s, 2 cores of a busy machine:

  | `GOGC` | 10,000 pods: memory at most; CPU to load; CPU of the changes | 100,000 pods: the same |
  | --- | --- | --- |
  | 100 (as it is) | 254 MB; 2.8 s; 7.5% of a core | 1,160 MB; 27 s; 7 to 9% |
  | 75 | | 1,000 MB; 28 s; 10% |
  | 50 | 194 MB; 3.2 s; 9% | 820 MB; 32 s; 9 to 10% |
  | 25 | 169 MB; 4.8 s; 13% | 630 MB; 46 s; 13% |
  | 100, with a limit of 400 MB | | 594 MB; 60 s; **145%** |

  50 takes 30% of the memory away for 10 to 20% more CPU while a list loads. A memory limit is no way to do it: what is live at 100,000 pods is 430 MB, and with a limit below that the collector never rests. It stays at 100, since the gain is in large clusters only; who has one can set `GOGC=50` in the environment.
- **Use the maps of a decoded object again.** They are 2.6 GB of the 4.5 GB allocated for the page; perhaps 2 to 3 s of its 15 s of CPU. It needs a new rule for Sinks, enrichers and plugins: nobody holds an object, or a part of it, once it is projected.
- **Cells by column instead of by Record**, with a table of the texts of each column: perhaps 20 MB instead of 60 MB for 100,000 pods. It changes the Record, which everything reads.
- **Keep Stores on disk** and show them, marked as old, while the list loads: a page in about a second for a cluster seen before. It writes what a cluster holds to the user's disk, and needs a state "from before" that no row may hide.
- **Count before loading**: a list with `limit=1` says how many objects there are (`remainingItemCount`), so the page could give the number of pods after one request. It needs a number on the page that is not yet the sum of its states.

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
- The stripped object as JSON bytes, packed (below), unless the Store is in rows-only mode.

Stripped before storing:

- `metadata.managedFields` (often 30 to 40 percent of an object, never shown in lists).
- The `kubectl.kubernetes.io/last-applied-configuration` annotation (a full copy of the object).
- `data` and `stringData` values of Secrets (key names are kept). The list never shows values, and keeping every Secret of the cluster in process memory for no reason is a liability. `binaryData` of ConfigMaps.
- What counts as a Secret (or ConfigMap) is decided per object from its own `apiVersion` and `kind` as the API server sent them, or from the Store's parsed group and resource in any version, never from how the request spelled the GVR. Stores also accept only the spelling discovery uses (group, `core` for the empty group, version and resource, each in lowercase DNS syntax) and refuse any other with `INVALID_ARGUMENT`, because client-go lowercases the resource and path-joins the version: before this rule `core.v1.Secrets` and `core.v1/.secrets` reached `/api/v1/secrets` under Stores of their own, unstripped (review wave 7).

**Packed** (`realtime.Packed`, `store/pack.go`): objects of one kind are mostly the same text, and a list has those of one workload next to each other. So each ingest worker compresses (S2, `klauspost/compress`) an object against a dictionary that is another object of the Store: the first one, then whichever the current one served badly (more than a quarter of the JSON left), at most every 64 objects. A pod of 5.2 KB takes about 420 bytes when its workload is there, and about 1.1 to 1.6 KB in a cluster of thousands of small workloads or after every object has changed three times; packing costs 4 µs and reading 3 µs, of about 130 µs for a pod. The packer reads back what it wrote and keeps the JSON plain if that is not it, so no fault of the library can show an object wrong. The first 64 KB of each worker stay plain, because a dictionary with its table (32 KB) is more than a small Store could save. `Record.Object.JSON()` gives the JSON, byte for byte as before; every reader but the backfill asks for one object at a time.

The stored bytes are the object **before** klados enrichers ran. Enricher outputs live in cells, not in the object. Export and the detail view therefore show the real object, not one with klados fields injected into `status` (today they do). Re-running the Go enrichers costs 17 µs per pod, so recomputing from the stored bytes is cheap.

The detail page's YAML editor still fetches the full object with `GetResource` (with managedFields, and a fresh resource version for conflict detection).

### 5.4 When caches start and stop

- A Source starts when the first subscriber needs it: a View, an object watch, or an internal consumer (plugin `k8s.watch`, the Related tab's child index).
- Each subscription holds a reference. Session end (window closed, crashed, socket dropped) releases every reference that Session held. There is no client-side "stop" call to forget.
- When the count reaches zero, a grace timer starts. Proposed: 2 minutes (today 30 s), so list, detail, back is free. If a subscriber returns within the grace period, the Source is reused with no API traffic.
- Idle Sources beyond the grace period are stopped. The memory budget can evict idle Sources earlier (least recently used).
- **The memory of a Store that goes is given back at once.** When a Store of more than 16 MB stops, two garbage collections run: an idle process would otherwise wait up to two minutes for the next one, and the Go runtime returns to the system only what the collection before the last did not need. Leaving a cluster of 100,000 pods gives its memory back 2.5 minutes later (the 30 s of its Views and the 2 minutes of its Stores), not 4.5.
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
- **A new column at runtime** (a plugin loads, the user adds a custom column) bumps the column-set version and starts a **backfill**: decode the stored bytes, run the enrichers, evaluate the new column, using all cores. At 100k pods that is about 7 s of CPU, or under a second across 12 cores. Views show the column as "computing" until the backfill reaches them. In rows-only mode there are no stored bytes, so the Source relists instead. As built, the backfill computes only the new cells, in chunks, visible rows first: 6.3.1.
- **Enrichers that depend on state outside the object** (the node enricher reads drain state, `internal/resource/enrichers/node.go:76`) declare that dependency. The owning service tells the Projector, which announces `Projector.OnReproject(context, gvr, keys)`; the Stores of that context and GVR re-run projection for those objects (task 2b moved this from a `Store.Reproject` nobody could reach; task 6 added the context, because drain state is per context and node, and `Project` takes it too). Today such changes show up only after the next unrelated update.

### 6.3.1 As built: template cells and the incremental backfill (2026-12-20)

Code: `internal/realtime/projection` (`projector.go`, `governor.go`),
`internal/realtime/store/backfill.go` and `pace.go`, the focus in
`internal/realtime/view`, the plugin side in `internal/plugin/columns.go`.
The contract is in `internal/realtime/store.go` (Projector, ColumnSet,
`Record.Cell`, `BackfillFocus`).

**Template cells are columns from the plugin's load.** The `cel:` cells of a
loaded plugin's view tables (columns and `rowKey`) and views (`filter`,
`facets`) join the kind's column set when the plugin loads
(`PLUGIN_UI.md` 14.2.3), so ingest computes them and opening a template costs
no pass. `Registry.MergeDescriptor` appends each as `resource.Column{ID:
"cel:<expr>", Expr, TemplateOf: "<plugin>#<load>"}`. Every `cel:` cell, a
template's or a filter's, has `sort:cel:<expr>` as an alias, and requiring
`sort:cel:<expr>` requires the cell. In a `cel:` cell `self` and `row` are the
object; other expressions evaluate as before (the corpus golden did not move).
Limits and the cost governor are in 14.2.3 of `PLUGIN_UI.md`.

**Cells carry their definition.** Each id of a set has a generation of its
definition (expression and how it evaluates), and the sets of one GVR share
its newest set (`LatestColumns`):

- `ColumnSet.Carry` says which cells of a Record on an older set are still
  right: same id, same generation;
- `Record.Cell` answers by the newest set. An id it added or redefined is
  `CellPending` until the Store reprojects the Record; one it dropped is
  absent at once. `Record.OwnCell` is the Record's own cell, and Views key
  their indexes by it, because a sort key must not change while the Record
  does not;
- a set that returns to an earlier content (a plugin reloaded, a filter closed
  and opened again) is the earlier `*ColumnSet` again; the Projector keeps the
  last four. Records still on it need nothing;
- an incremental Project call names its ids with their generations, and the
  Projector keeps the evaluator of each generation, up to 256 per GVR. A
  retired generation is never issued again, so a cell labelled with a
  generation always holds that definition's value.

**The pass.** One loop per Store serves column-set changes and `OnReproject`,
and holds this whatever interleaves: *once a column set, or the state outside
the objects (a plugin's output or load, drain state), has changed and the
Store has settled, every entry was projected against the newest set and after
the last such change, and every entry brought up to date has a new Record
version, so every row a client holds is sent again.* It is kept by reading off
each entry whether it is behind, not by remembering what a pass did:

- an entry is behind when its `ColumnSet` is not the newest, when its
  `Record.Epoch` is not the Store's (counted up by an `OnReproject` of
  everything; four bytes that fit where the struct had padding), or when its
  UID is in the step's redo set (an `OnReproject` by key);
- the loop queues a barrier before it scans: what was queued before the change
  is then committed and visible, what is queued later is projected after it;
- it scans again after its last chunk until nothing is behind;
- a relist treats an object at an unchanged resourceVersion whose entry is
  behind as changed.

The scan (pointer compares under the read lock) sorts the entries into those
that need cells and those that only drop cells.

- Computing runs in chunks of 512 (`store.Config.BackfillChunk`). A chunk is
  jobs on the ingest queues followed by a barrier, and the next chunk starts
  once it is committed: live updates wait at most one chunk, and at most one
  chunk of objects is decoded at a time. A job decodes the stored object and
  calls `Project` with a set of only the missing ids; every other cell is
  carried over. Go enrichers still run, since a new expression may read what
  they write.
- An entry behind on state outside its object gets every cell again, one only
  behind on columns the missing ones.
- Focus first: a View that serves a window holding Records behind the newest
  set, or whose set changed under its last window, calls
  `BackfillFocus.FocusBackfill` with those UIDs, and the next chunk takes
  them first. Keyed reprojections come next, in at most half of a chunk while
  a pass has work left, so a plugin whose output keeps coming cannot hold it
  up.
- Records that only drop cells are remapped (no decode, no `Project`) after
  `ShrinkDelay`, 10 minutes (30 s until 2026-12-24). `Record.Cell` hides the
  dropped cells meanwhile, and a set that grows back first costs nothing. The
  delay is longer than an unreferenced Store lives: one that is about to go
  was copied first, which took 340 MB more for two clusters just left.
- A newer change ends a pass at the next chunk, whatever started the pass;
  the next one scans again and goes on from where each Record is. A Store that
  stops ends its pass.
- A rows-only Store has no stored objects: a step with entries that need cells
  relists, one relist at a time, and the end of its list asks for another
  scan, because a change during the list leaves the objects already delivered
  behind. Steps relist independently.
- Memory: between chunks, when the heap holds more than a quarter of the
  cache budget (at least 64 MiB) above what the last collection found live,
  the pass collects (`runtime.GC`). Go lets the heap grow to twice the live
  heap before it collects, which at 100k pods is a second cache's worth of
  garbage from decoding. Only backfills pace; ingest never does.

**What Views see.** The contract of `realtime.View` is unchanged. A sort or
CEL filter cell a Record lacks is pending for a backfill: the Record sorts
last or does not match, and the View reports `SYNCING` "computing N rows"
until none is left. A cell whose definition changed under the same id counts
too: the Record keeps its old place until it is redone, and the View says
`SYNCING` meanwhile. Cells pending for details are still told apart by
`Record.MetadataOnly` and the Record's own cell. A Session sends
`CELL_STATE_PENDING` for a cell a backfill is computing (`Record.Cell`) in
rows it sends during the pass. Rows a client already holds keep what they
showed until their Record changes. One case has no new Record: rows sent
between a plugin's unload and its load lack its cells, and when the set then
returns to the earlier one the Records are current as they are. The Session
therefore remembers the newest set each row and watched object was sent by,
and sends it again when it now has a value the client was not sent; Views and
object watches announce every change of the set.

**Measured** (`mise run load:columns`, `TestLoadColumns`): 100,000 synthetic
pods over loopback HTTP, built-in descriptors, 1 GiB budget, `taskset -c
6-11`, `GOMAXPROCS=6`, a scrubbed environment, before (main at e6df3a5) and
after interleaved, three runs each, min / median / max. The columns are T0's
ready count and image tag, then two more; they are required as `cel:` ids,
which changes the column set as a plugin load does, so the same test runs on
both builds. The machine was shared (load average 7 to 17 on 12 threads), so
times and CPU seconds are noisy; counts, bytes allocated and heap figures
are reliable.

| Measurement | Before | After |
|---|---|---|
| **The plain list** (`TestLoad`, six runs each): first rows | 50 ms (all) | 50 / 50 / 60 ms |
| LIVE | 5.70 / 6.67 / 9.02 s | 5.59 / 6.59 / 16.33 s (the slowest at load average 50) |
| Cold sync CPU | 24.8 / 26.4 / 31.7 s | 25.4 / 27.0 / 35.4 s |
| Peak heap during the sync | 1,383 / 1,396 / 1,457 MB | 1,376 / 1,404 / 1,480 MB |
| Rollout, 1,000 changes/s: CPU | 0.35 / 0.36 / 0.39 cores (327 / 336 / 365 µs a change) | 0.35 / 0.35 / 0.46 cores (322 / 329 / 429 µs) |
| Change to window | p50 50.3 / 50.4 / 50.8 ms, p99 52.2 / 58.5 / 73.5 ms | p50 50.3 / 50.4 / 51.2 ms, p99 51.9 / 55.8 / 69.5 ms |
| **1 column on the warm Store**: 100 rows in the middle show it | 3,763 / 3,809 / 6,288 ms | 18 / 18 / 44 ms |
| Every pod has it | 3,807 / 3,857 / 6,349 ms | 3,186 / 3,374 / 5,894 ms |
| CPU | 12.8 / 12.9 / 15.4 s | 11.7 / 12.7 / 14.5 s |
| Allocated | 5,959 MiB | 5,371 MiB |
| Peak heap above the live heap (701 MiB) | 1,257 / 1,312 / 1,377 MiB | 278 MiB (all three) |
| Live heap growth during the pass | 355 / 381 / 408 MiB | 5 MiB |
| **4 columns on the warm Store**: 100 rows show them | 4,065 / 4,146 / 4,655 ms | 18 / 24 / 47 ms |
| Every pod has them | 4,087 / 4,160 / 4,675 ms | 3,783 / 3,900 / 5,902 ms |
| CPU | 13.5 / 13.7 / 15.8 s | 13.4 / 14.7 / 15.8 s |
| Allocated | 6,226 MiB | 5,632 MiB |
| Peak heap above the live heap | 1,385 / 1,391 / 1,413 MiB | 292 MiB (all three) |
| Live heap growth | 394 / 407 / 433 MiB | 36 MiB (the cells themselves) |
| **Known before the list loads**, 1 and 4 columns: Project calls | 100,000 (one per pod) | 100,000 |
| LIVE, 1 / 4 columns | 5.78 / 9.04 / 10.30 s; 6.45 / 9.41 / 14.61 s | 6.71 / 8.37 / 10.02 s; 7.02 / 7.66 / 7.70 s |
| Heap of the loaded list, 1 / 4 columns | 683 / 714 MiB | 683 / 715 MiB (680 MiB without) |
| **1,000,000 pods, rows-only** (2 GiB budget, one run each): LIVE, CPU | 93.9 s, 368 s | 83.1 s, 365 s |
| Rollout at 1M | 0.62 cores, p99 55 ms | 0.63 cores, p99 72 ms |

"Before" for columns known at load requires them before the list opens,
which also cost no pass on main: what changed is that a plugin's template
cells are always known at load. Reading the figures: the plain list did not
change (the minima, from the runs at load average 7 to 9, agree within 3 %;
counts and the heap per object, 7,136 B, are identical). A new column on a
warm Store now shows in the visible rows within one or two chunks instead
of after the whole pass, the transient heap is bounded by the pacing, and
no second copy of the cache builds up; CPU and wall time for the whole pass
fall by 0 to 15 %, not by half.

The pass is still decode-bound: in a profile of the two-column pass,
decoding the stored JSON is about half the CPU and the collector a fifth;
`Project` is a sixth, two thirds of it the pod enricher. Computing only
the new cells therefore saves what the other columns cost, not the decode. A
faster decoder of stored bytes is the next lever; at 1,000,000 pods in
rows-only mode a new column still relists.

### 6.4 Go enrichers

They run in the worker, on the freshly decoded object that the worker owns, before CEL. Because nothing else holds that object, mutating it is safe. (With an informer, the stored object is shared and must not be mutated; the audit flagged this.) The `Enricher` interface stays as it is. The `EnricherRegistry` gets a lock or copy-on-write snapshot, because plugin reloads change it while workers read it (today it has no lock, `internal/resource/enricher.go`).

### 6.5 Wasm plugin enrichers: untrusted, so asynchronous

Before, plugin enrichers ran inline on every list and watch event, under one mutex per plugin, with no deadline (the audit reproduced a plugin hanging the whole process). Now they **never run on the ingest path**:

- **Built-in cells first.** A Record is committed and visible as soon as the Go enrichers and the built-in cells are done. Plugin cells start as "pending".
- **Per-plugin executor.** Each plugin instance gets one goroutine with a bounded queue. Queue entries are keys, not objects, and **latest wins**: an object that changes ten times while queued is enriched once, at its newest version. The executor reads the stored bytes when it picks up the key.
- **Deadlines and limits.** Each call gets a timeout (proposed: 50 ms per object, or a batch call `plugin_enrich_batch` with a deadline per batch), wazero `WithCloseOnContextDone(true)` so a looping guest is actually stopped, `WithMemoryLimitPages`, and a cap on result size.
- **Circuit breaker.** After N failures or timeouts in a window, the plugin's cells for that GVR become "unavailable", the plugin is marked degraded in the UI, and its queue is dropped. Retry happens on manual reload.
- **Output goes to its own namespace.** A plugin enricher returns a small object that is stored as `plugins.<pluginName>` on the Record, instead of being deep-merged into the Kubernetes object (today's merge logs a warning per overwritten field and turns integers into floats). Plugin CEL columns reference it as `plugins.certManager.expiresIn`; `plugins` is an extra CEL variable.
- **Re-entrancy is impossible by construction.** Host calls made from inside an enricher use non-enriching reads (`GetRaw`, `ListRaw`) and never call back into a guest.
- **Permission.** A plugin receives objects only for GVRs it holds `get` permission for.

Cost at scale: I did not measure Wasm call overhead. With JSON marshalling in and out it is probably 50 to 200 µs per object. Initial backfill for 100k pods would take 5 to 20 s of one core per plugin per GVR, running in the background while the list is already usable. A slow or trapping plugin delays its own cells, nothing else.

**As built (task 8).** `internal/plugin` (`wasm_runtime.go`, `enrichment.go`, `watch.go`, `objectstream.go`). Measured with an SDK-built standard Go reactor under wazero's compiler: about 0.2 ms per call for a tiny object and 1.1 to 1.2 ms for a 5 KB pod, nearly all of it the guest's JSON decoding, so the estimate above was 5 to 20 times low; a backfill of 100k 5 KB pods took 107 s for one plugin while the built-in cells were visible after 0.4 s. Decisions: the per-call deadline is 250 ms, not 50 ms, because host reads inside an enricher go to the API server; a timeout, trap or guest exit opens the breaker at once (the module's state is no longer trustworthy, and a timeout closes it), five oversized or malformed results within a minute do too; the executor serves the old list path's inline calls first and background keys after, so both paths share one goroutine per plugin; enrichment attaches through a `Stores` wrapper and outputs reach Records through a `Projector` wrapper and `OnReproject`, so `internal/realtime` did not change; plugin list columns are Projector columns with ids `<plugin>/<id>`. `plugin_enrich_batch` was not built: at these costs the fixed part per call is a fifth of the total.

### 6.6 Renderers, including plugin renderers

The webview no longer has full objects, so renderers receive **cell values**.

- Built-in renderers (`text`, `badge`, `age`, `progress`) take the cell value as they do now.
- `containers` today receives the whole pod (`ContainerSquares.svelte:52`). It becomes a JSON cell computed by the pod enricher (a compact list of per-container state, about 50 bytes per container).
- `controlledBy` becomes a JSON cell holding the controller owner reference (`{apiVersion, kind, name}`).
- **As built, plugins mostly draw with templates** (`PLUGIN_UI.md`): a `listColumn` template is a column whose cells the Projector computes and that the app's own cell renderers draw, and so are the columns of a template's view table (6.3). What follows is for the Svelte components, which go away two releases after `ui/1.0`.
- **Plugin list column components** get `{value, inputs, ref, ctx}` instead of `resource`. `value` is the column's expression result, `inputs` are the column's declared extra expressions, `ref` is `{context, gvr, namespace, name, uid}`, `ctx` is the plugin context. A plugin that truly needs the whole object declares `needsObject: true`. The frontend then fetches full objects **for visible rows only** through `Session.FetchObjects(keys)`, served from the Store's bytes, cached by `uid@resourceVersion`, at most window-plus-overscan objects. This is a breaking change for plugin authors (question 2 in section 18).
- Overview fields and action `disabledWhen` in the drawer are evaluated server-side too and arrive with the single-object watch (section 9). With that, cel-js can be removed from the frontend entirely.

### 6.7 Filtering and search

- **Smart search terms** (free text, `name:`, `namespace:`, `label:`, `annotation:`, negation) are parsed in the frontend as today (`frontend/src/lib/search/parser.ts`) and sent as a structured `Filter` message. The server evaluates them against Record fields. Semantics stay the same as `frontend/src/lib/search/filter.ts`.
- **Saved filters** (labels, annotations, a search string; `docs/saved-filters.md`) map onto the same `Filter` message. Their storage does not change.
- **Optional CEL filter** (`where: status.restartCount > 5`), compiled with the cost limits above. Not required for the first version. It is a derived cell (`cel:<expression>`) the View requires from the Projector: computed at ingest and in one background backfill per new expression, never by decoding stored objects per query (that would be about 8.5 s of CPU per keystroke at 100k pods). A UI applies it on submit. An expression that does not compile is the view status `INVALID_QUERY`.
- **Multi-namespace selection** is part of the View's scope, not a client-side filter.
- **Autocomplete counts** (label keys and values, namespaces) currently scan all items in the webview (`frontend/src/lib/search/autocomplete.ts`). They become a `Facets` request on the View: the server counts over the View's scope, returning the top N.

#### 6.7.1 Cells: facets, sums and a filter by value (2026-12-23)

Code: `internal/realtime/view/facets.go`, `sum.go`, `member.go`; the contract is on `realtime.View`, `FacetResult`, `SumResult` and in `realtime.proto` (`KIND_CELL`, `FIELD_CELL`, feature `cell_facets`).

- **A tally** counts one facet, or adds up one cell. The first request scans the rows once, on every core, under the View's lock; from then on the family goroutine takes the old Record's cell back and counts the new one's with every change it applies, so 50 changes a second cost about 0.3 ms a second whatever the number of rows. A rebuild (bind, settle, a burst) counts again. A tally that nobody has read for a minute, through 100 changes that notified its View's readers, is dropped; at most 32 are kept per family and per member. **What nobody asks for costs no memory and no work.** The tables of labels, annotations and namespaces are tallies too and are dropped by the same rule.
- **Values.** The spelling is `Cell.FacetValue`: a text of at most 256 bytes, numbers and booleans written out, null and the empty text as `""`. Rows without such a value are counted apart (`FacetRest`): `pending` (a backfill, details, a plugin), `unavailable` (also every row when the kind has no such column), `error`, and `other` (a time, a list, a longer text). A cell with more than 10,000 distinct values stops being listed: `values` is empty, `truncated` is set, and its rows are `other` until the tally is built anew.
- **Over which rows.** A `KIND_CELL` facet is over the rows that pass the filter, its own terms on that cell apart, because a value chosen from a column must not hide the column's other values. The other kinds stay over the scope.
- **For plugin templates** (`PLUGIN_UI.md` 4.6.1), in Go only and not in the protocol: `FacetItems` counts a list under each of its items, as often as it has it, and is over the View's rows, all of the filter included; `SumRequest.By` gives the sum for each value of another cell, the largest first. Both are tallies like the others: over 100,000 rows the first request costs about 27 ms on two cores and a change about 1 µs more than without it, and a View that nobody asks for them pays nothing.
- **What a cell is** follows the Record (`Record.OwnCell`), as in the order index. Cells of a definition that the newest set replaced are pending until the Store has computed them again; when the set defines the counted cell otherwise, its tally is dropped and the readers are told.
- **Sums** are exact: integers and quantities are added as billionths in a big integer, doubles as multiples of the smallest double, so taking a value back leaves nothing behind and the result does not depend on the order of changes.
- **A filter by value** (`FIELD_CELL`: a column id and any of several values) reads the cells that are there; of a `cel:` cell that it names the View asks for the computation itself, as for its CEL filter. So a template's view is scoped by a value of the panel's object (`args`) with a constant and no new expression. It behaves as a CEL filter does while they are not: such a row does not match, the View is `SYNCING`, and details on demand are asked for. Counting alone asks for none, it says `pending`. While the kind has no such column, the View is `INVALID_QUERY` with `there is no column "x"`, and recovers when the column comes (a plugin that loads later).
- **In the search box**: `column:status=Running` (`col:` for short). The key is the column's id in lower case, with `-` for spaces; the box offers the columns, then the values with their counts and what is in none. Several values of a column are alternatives; `column:status` is "has a value" and `-column:status` "has none". "Has none" is one of the alternatives too. It is text like the other terms, so saved filters, exports and "select all matching" go by it. Columns of times, containers and owners are not offered. The native client has it too, by the same table of cases (`testdata/search`); a column that is not there is refused at its box, with the rows left as they are.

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
| Detail page | One-shot `GetResource`, not live | `WatchObject`; if no Store covers the object, a single-object Source (`fieldSelector metadata.name=...`) | Becomes live. Every YAML view, edit and copy (drawer, detail page, row menu, bottom panel, pop-out) and the overview's label editor read the object with `GetResource`; `UpdateResource` refuses an object taken from the cache (`frontend/src/lib/realtime/cache-marks.ts`) |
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

- **Drawer, detail page:** `ObjectStore` over `WatchObject` with the object and the descriptor's `overview:<label>` and `action:<name>` cells; `LiveResourceDetail` provides them to the panels through `live-detail.ts`, so cel-js is not used for them. The watch follows the name, so a recreated object replaces the shown one; a deleted one stays on screen with the "no longer exists" banner. Rows-only Stores fall back to `GetResource`. The drawer opens in the click's frame: the row hands over its uid, namespace, name and visible non-plugin cells (`row-preview.ts`), and until the object arrives the drawer shows them under the same header with a thin loading bar and "Loading details…" (`LiveDetailPreview`, `[data-detail-preview]`); the object then replaces the preview without remounting the drawer. Only the object of the current selection is shown (target, name, namespace, and kind when known), so closing or clicking another row before an object arrives never shows the wrong one; a missing object closes the drawer with "Resource not found". A detail page reached from a Related row gets the same preview through a one-shot handoff; one opened from a link says "Loading...". Secrets: the cached object lists the keys with blanked values (`redacted_fields`); the Data tab, a template, reads one with `RevealSecret` only when the user reveals or copies it, and drops it when the Secret changes (`docs/PLUGIN_UI.md`, 4.3.16).
- **Events tab, pod banner:** `ViewObjects`, a small view (`involvedObject.uid=<uid>`, the object's namespace) whose window rows are fetched as objects with `FetchObjects` and cached by `uid@version`. The banner opens its view only while the pod is unhealthy.
- **Related tab:** one owner-UID view per known child kind (`components/detail/related.ts`, at most four, namespace-scoped, closed with the tab), rows only. Warm Stores of other kinds are not searched: the `Store` interface has no owner index or enumeration, so owners outside the table show "no known child kinds". `internal/realtime/related/` was not needed. Since 2026-12-25 the tab is a template (`internal/plugin/ui/builtin/related.yaml`) with this panel as its `related` block, below what selects, scales and leads to the pods: `lookupAll` over the namespace's Stores, closed with the tab, too.
- **Event stream page:** a View of all events, sorted, in the server, over which `internal/ui/events` filters, groups and counts; its rows go over `/ws/events` and not over the Session (`internal/server/events.go`, NATIVE_PORT_PLAN.md 7.9.1). Before that it had the newest 500 events alone.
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

TanStack Virtual gets `count = total`. On every change of the virtual range, the list calls `store.setWindow(start − overscan, end + overscan, anchorUid)` (debounced to an animation frame), with overscan of about two screens. Rows not yet loaded render as skeletons. On loopback a window round-trip is a few milliseconds, so skeletons appear only during fast scrolling of very large lists. When `offset` comes back different from the request (anchoring), the list adjusts `scrollTop` by the difference times the row height.

**As built in step 1 (after the real-cluster findings):**

- **Pinned row.** The row under the pointer does not move. `ViewTable` hands `ViewStore.setPin` the index of the row to keep in place: the row under the last pointer position, else the active row while the grid has focus and the keyboard moved it last (keyboard users; a click's focus outlives the pointer and would otherwise hold the list off its top for good), else the selected row when it is on screen; the window anchors on it (`anchor_uid`, `anchor_index`), also at the top of the list, and the scroll correction keeps it at the same screen position when rows are inserted or removed above it and when the sort is applied at the end of a load, however far it moves (the click lands where the user aimed). Without a pin the first fully visible row (the first loaded one from there) anchors once the list is scrolled by at least a row, with the same correction, so a list scrolled during a load keeps the row the user was reading in place when the sort applies; a list at its top stays there and shows the first rows of the sorted list. A sort or filter the user changes starts again from the top. When the pinned row itself goes, the server's nearest-neighbour fallback keeps the neighbour in place and the pin moves to whatever is under the pointer at the next frame. The list cannot scroll above its top or past its end, so a pinned row near either edge of a short list can still move by the rows that do not fit.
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

**Done (stage D of `docs/DEFAULT_ENGINE_PLAN.md`, 2026-12-14),** except what was deliberately kept:

- `ListResourcesWithVersion` (the RPC and handler): the unary `ListResources` facade (plugin `ctx.k8s.list` and a few detail panels) is built on it. Its facade export is gone.
- The Hub with its coalescing, `EventService.Subscribe` and the stream multiplexer in `wails-runtime.ts`: they carry the small UI topics until the optional stage C moves topics onto the Session. Nothing sends `watch:` topics any more.
- `internal/helm/continuation.go`: the Helm list, history, diff, detail and owned-resources reads reassemble chunked release Secrets with it.
- `DataTable`: the cluster list and the port-forward page use it.

The list as planned, at the end of the migration:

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

Status (2026-12-14): steps 1 to 6 and 8 are done. Step 7 is the optional stage C of `docs/DEFAULT_ENGINE_PLAN.md`, not started.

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
- **Decided for later steps, built since (section 22):** a per-kind load plan (ordered steps, each with an optional server-side filter and a fidelity of metadata-only or full). A "metadata first" setting (a metadata-only sweep of a kind, then a full sweep) with a global default and a per-cluster override; whether the second sweep runs is itself a setting that defaults to always. Secrets are the first intended user of load plans (non-Helm Secrets in full, Helm release Secrets as metadata only, so their payloads are not downloaded for the list); the owner proposed the split and confirmed the metadata-only variant on 2026-11-30 (22.17).

**After the load-plan step (section 22) was merged and tried on a real cluster (2026-12-02; Secrets live in 0.84 s and 0.80 MB against 13 to 18 s and 45 MB, no rows disturbed), the owner answered "all as recommended":**

- Wasm plugin `k8s.watch` is served from the realtime cache whether or not `experimental.newListEngine` is on, so plugins watching Secrets get Helm release Secrets as metadata-only (`partial: true`) objects in both cases. Kept as is.
- The cluster settings page saves by read-then-write of the whole `ClusterPrefs` entry; a server-side setter that merges only the changed fields is a follow-up. Done: `ConfigService.UpdateClusterSettings` takes a patch of only the page's fields (an absent key is left alone; null, "" or [] inherits; an unknown `fullSweep` is `invalid_argument`) and applies it to a copy of the entry under the config lock, saving and emitting `config:updated` only when the entry changed. The page sends only the fields that changed, waits for a pause in typing (flushed on blur and on leaving the page), and puts a control back to the stored value when a save fails.
- `HelmService.OnClusterConnected` becomes a metadata-only probe (a small separate change).
- The owner asked for a plan for making the new engine the default (section 13 steps 5, 7 and 8; task 9 of section 19), and for the unconfirmed assumptions below (questions 8, 9, 10, 12) to be presented for review.
- **The plan is `docs/DEFAULT_ENGINE_PLAN.md`, approved on 2026-12-02 with every recommendation accepted.** Questions 8, 9, 10 and 12 are thereby confirmed as built: exports contain the stored objects (Secret values blanked; the summary is to say how many Secrets are redacted); the Related tab starts bounded watches for the known child kinds; frontend plugin `ctx.k8s.watch` moves to the Session object stream (snapshot, 2,000 objects, stripped and partial objects, 16 streams per window; a documented breaking change); `klados serve` has no per-user identity until it has per-user credentials. Copy YAML and View YAML read the real object with `GetResource`.
- **Data-loss bug found and fixed (2026-12-02):** on the new engine the YAML tab, View/Copy YAML and the overview's label editor worked on the cache's stripped copy, so saving (a full replace) wrote empty Secret values and binaryData and dropped last-applied; they now read `GetResource`, and `UpdateResource` refuses cached objects. Secrets edited this way with the setting on before the fix may have lost their values.
- **Default flipped (2026-12-02, `DEFAULT_ENGINE_PLAN.md` task B1):** the new list engine is on unless `experimental.newListEngine` is `false` (absent or `true` means on; turning it on again removes the field), in the desktop app and `klados serve`; the old engine stays behind the Settings toggle for the owner's trial, and the "new list engine" badge is gone. This supersedes the "off by default" rollout assumption above.
- **Stage D done (2026-12-14) at the owner's go:** the old list pipeline and the engine setting are deleted (`docs/DEFAULT_ENGINE_PLAN.md`); section 12 lists what was kept.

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
- **Open notes for later tasks:** View indices are outside the cache budget. `Facets` maintains its counts (6.7.1). (Views have a grace period since task 6.)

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
- **Plugin panels** (later, `docs/PLUGIN_UI.md` task T10, notes in its section 3.11) ride the Session behind `Welcome.features` "panels", which comes with the versions the host speaks ("model/1.0", "ui/1.0"): `OpenPanel` (18), `ClosePanel` (19), `PanelState` (15, data credit class, the whole resolved model as `model_json`, latest wins), `SubKind` `PANEL`, `Limits.max_panels` (128) and `max_panels_per_plugin` (32). Numbers 20 and 21 (client) and 16 and 17 (server) are reserved for paged rows, form input and action results. The Session keeps no model per window, only the revision it last sent. It is the one subscription whose first settled state does not wait for the tick: until a window has been sent a state that is not LOADING, the panel's notifications flush at once. A Backend without `Panels` refuses `OpenPanel` with `UNIMPLEMENTED`; the frontend never sends one to a server without the feature.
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

---

## 22. Load plans: metadata first, Secrets without Helm payloads

Status: approved (22.17); all seven tasks are built, the integration pass and its measurements are in 22.20 (task 1, the contract: 22.12, 22.18). Step 2 of the work that started with the real-cluster findings (section 18, "After the owner tried the new engine on real clusters"). Baseline: `audit/wave-9` at `f3c191e` ("Merge audit/wave-8: cache-served first load, stable loading order, correct list status").

### 22.1 What this step is for

After step 1 a first load is a single cache-served list, gzip-compressed and decoded as it streams. 678 pods (6 MB, 818 KB gzipped) load in 1.3 s on the owner's remote cluster. One kind is still slow: 1,159 Secrets are 63 MB (45 MB gzipped) and take 13 to 18 s, and almost all of those bytes are Helm release payloads that the Store blanks on arrival (section 5.3), so the list pays for data it throws away. The owner also wants klados to cope with massive clusters, where even pods take tens of seconds.

Two owner proposals, one mechanism:

- **Secrets in two parts** (the owner: "first load non-helm, then load only-helm"). This design goes one step further, as proposed to the owner: non-Helm Secrets in full, Helm release Secrets (`type=helm.sh/release.v1`) as metadata only, so their payloads are never downloaded for the list. Everything a Helm Secret's row shows is known without the payload. The owner built on this without confirming it explicitly, so it is the default here and question Q1 asks for the confirmation.
- **Metadata first** (the owner: "first a [metadata-only] sweep over everything, and then a full sweep over everything"). Decided: a global default with a per-cluster override; whether the second, full sweep runs is a setting of its own, defaulting to always.

Both are a **load plan** per kind: an ordered list of steps, each a list-and-watch with an optional server-side field selector and a fidelity (metadata only, or full), declared in the resource descriptor so plugin-defined kinds can use one too.

The short version of what follows:

- A Store keeps its one-Store-per-key identity, but it now runs **one Source per step** and keeps the objects of each step apart, so a step's snapshot and deletes only ever touch that step's objects. Records carry a **fidelity**.
- A metadata Record shows the cells that need only metadata (and the fields the step's selector fixes, such as a Secret's `type`); every other cell is `PENDING` while a later step will fill it and `UNAVAILABLE` when none will.
- Rows still never move under the cursor: the requested sort is applied once, at the end of whichever sweep fills the sort column.
- Metadata-only is a large saving for some kinds and a modest one for others (22.2): Helm release Secrets, big ConfigMaps, TLS Secrets and CRDs with large specs shrink 9 to 600 times, small ConfigMaps 3 to 7 times, pods 2 to 4 times, deployments and events about 2 times, small Secrets hardly at all.

### 22.2 Measured: how much smaller is metadata only?

**What the API returns.** A list request with `Accept: application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1` returns a `PartialObjectMetadataList` whose items are `{kind: PartialObjectMetadata, apiVersion: meta.k8s.io/v1, metadata: …}`, and a watch with `as=PartialObjectMetadata` returns the same per event. The server builds each item from the object's whole `ObjectMeta` (`meta.AsPartialObjectMetadata`, `apimachinery/pkg/api/meta/meta.go:112`; `apiserver/pkg/endpoints/handlers/response.go:416-484` in v0.36.1), so it carries name, namespace, UID, resourceVersion, labels, annotations, owner references, finalizers, creation and deletion timestamps, **and `managedFields`**. There is no request option that leaves `managedFields` out (kubectl hides them on the client). Everything outside `metadata` is missing, including a Secret's `type`, its data key names and the object's real `kind` and `apiVersion`. The conversion happens in the response writer after storage, so a `resourceVersion="0"` metadata list is served from the watch cache exactly like a full one, with the same time to first byte, and is gzip-compressed above 128 KB like any other response (gzip level 1, `responsewriters/writers.go:155-159`). Field selectors apply as usual. client-go's metadata client sends `application/json` as a last alternative and decodes full objects if a server ignores the request (`client-go/metadata/metadata.go:222-240`); some aggregated API servers do.

**Sizes.** A throwaway program (outside the repository) built 500 synthetic objects per kind, marshalled each as the API server's full list and as the metadata list, and gzipped both at level 1. The pod is the one in `internal/realtime/source/testdata/pod.json` with identifiers, IPs, container IDs and image digests randomised per object; the others are hand-built to look like what Helm, kubectl, cert-manager and kube-prometheus-stack write, with `managedFields` derived from each object's own fields. Bytes per object, each list divided by 500:

| Kind (synthetic) | Full | Full, gzip | Metadata | Metadata, gzip | Metadata / full | Gzip, metadata / full | `managedFields` share of the metadata |
|---|---:|---:|---:|---:|---:|---:|---:|
| Pod, Deployment-owned | 7,276 | 662 | 3,183 | 155 | 44 % | 23 % | 79 % |
| Deployment, Helm-managed | 8,495 | 662 | 4,899 | 236 | 58 % | 36 % | 88 % |
| Deployment, `kubectl apply` (last-applied annotation) | 12,337 | 1,109 | 8,742 | 622 | 71 % | 56 % | 50 % |
| ConfigMap, 1.5 KB of data | 2,454 | 535 | 897 | 80 | 37 % | 15 % | 49 % |
| ConfigMap, 40 KB of data (a dashboard) | 41,115 | 11,356 | 897 | 79 | 2.2 % | 0.7 % | 49 % |
| Secret, Opaque, 3 short keys | 950 | 109 | 843 | 78 | 89 % | 72 % | 50 % |
| Secret, `kubernetes.io/tls` | 10,274 | 7,261 | 1,291 | 91 | 13 % | 1.3 % | 49 % |
| Secret, Helm release, 20 KB gzip payload | 36,253 | 25,925 | 670 | 83 | 1.8 % | 0.32 % | 45 % |
| Secret, Helm release, 40 KB gzip payload | 71,809 | 51,169 | 670 | 84 | 0.9 % | 0.16 % | 45 % |
| PrometheusRule (CRD, 40 alert rules) | 22,769 | 685 | 895 | 77 | 3.9 % | 11 % | 46 % |
| Event | 1,204 | 165 | 621 | 81 | 52 % | 49 % | 58 % |

JSON decode into a map, one goroutine, per object: pod 60 µs full against 25 µs metadata; Helm release Secret (40 KB payload) 249 against 5 µs; deployment 71 against 40 µs.

How far to trust these:

- **Raw sizes are realistic; gzip ratios of the full forms are optimistic** where objects are repetitive. The synthetic pods compress to 9 %; the owner's real pods compressed to 13.6 % (818 KB of 6 MB), because real pods of different workloads differ more. For pods, the gzipped metadata sweep is therefore somewhere between the 23 % measured and the 44 % raw ratio; 25 to 35 % is the planning figure here. The PrometheusRule's full form compresses to 3 % because its 40 rules repeat; a real rule set compresses less, which makes metadata look better, not worse.
- **The Helm payload model matches the owner's cluster.** Helm stores `base64(gzip(release JSON))` as the value of the single data key `release` (`helm.sh/helm/v4@v4.2.0/pkg/storage/driver/secrets.go:246-286`), which the API base64-encodes again. The synthetic payloads compress to 71 to 72 %; the owner's Secrets compressed to 71 % (45 of 63 MB).
- **`managedFields` are half to nine tenths of what a metadata response carries.** The Store strips them on arrival (section 5.3), so they are pure transfer and decode cost. For pods they are 79 % of the metadata response: without them a pod's metadata would be 681 bytes instead of 3,183.

**Where a metadata-first sweep is worth it.** It makes the whole row set (every name, the exact count, labels and annotations for search and facets, owners for the Related tab, the Age sort) arrive sooner, and it makes the complete load later, because the full sweep follows it. Today's rows already start appearing within 50 ms (step 1 streams the list), so metadata first does not change when the first rows appear; it changes when the last row appears.

| Kind | Row set complete, compared with one full sweep (bandwidth-bound link) | Extra transfer for the two sweeps | Verdict |
|---|---|---|---|
| Helm release Secrets, ConfigMaps holding files, TLS Secrets, CRDs with large specs or statuses | 9 to 600 times sooner | +0.2 to 11 % | Clearly worth it; for Helm release Secrets the metadata form is all the list needs (22.10) |
| ConfigMaps with small data | 2.7 to 6.7 times | +15 to 37 % | Worth it |
| Pods | 2.3 to 4.3 times | +23 to 44 % | Helps on massive clusters, at a real price |
| Deployments, ReplicaSets and other workload controllers | 1.7 to 2.8 times (Helm or server-side apply); 1.4 to 1.8 times (`kubectl apply`, whose last-applied annotation is a full copy of the spec inside the metadata) | +36 to 71 % | Marginal |
| Events | about 2 times, but almost none of its columns are metadata | +49 to 52 % | Not worth it (opted out, 22.3) |
| Small Secrets (Opaque) | 1.1 to 1.4 times | +72 to 89 % | Not worth it |

Said plainly, because the owner proposed metadata first for massive clusters and pods are what massive clusters have most of: **for pods it is a 2.3 to 4.3 times faster row set, not a 10 times one**, at a quarter to a half more transfer and API server serialisation for the complete load. At 100k pods on a link that moves 3 MB/s of gzip (the rate the owner's Secrets load implies), a single full sweep is about 66 to 120 MB and 22 to 40 s; a metadata sweep is about 16 to 35 MB and 5 to 12 s, after which the full sweep still takes the 22 to 40 s. Over loopback or a fast LAN the gain is decode CPU (25 against 60 µs per pod), about 2.4 times. For a kind whose list columns all come from metadata (any CRD without a descriptor shows Name, Namespace and Age, the fallback columns), the metadata sweep is the whole list and the full sweep only feeds the drawer and export, which is where "run the second sweep: on demand" (22.9) pays off most.

### 22.3 Load plans: declaration and precedence

**A step** is one list-and-watch over the Store's key: a field selector ANDed with the key's own (empty for every list Store), and a fidelity, `full` or `metadata`. A metadata step may also declare **constant cells** by column id, for values known by convention rather than read from the object (Helm release Secrets: `Keys` is 1).

**A plan** has two parts:

- `steps`: the steady state, from the descriptor. Their selectors **partition** the kind: every object matches exactly one step. Without a declared plan there is one full step without a selector, which is today's behaviour.
- `first`: the optional metadata sweep of everything, added by the metadata-first setting. It runs before `steps` and is **retired** once every step has loaded (22.4).

Why two parts instead of one free-form ordered list: if the descriptor's steps partition the kind, a delete or a snapshot on one step can never be confused with another step's objects, and once they have loaded nothing else is needed, so the first sweep can be stopped and forgotten. A free-form list where later steps override earlier ones for the objects they cover would keep earlier sweeps running for whatever later ones do not cover, with every object of the overlap held and watched twice. The owner's examples map onto this shape as follows:

| Case | `first` | `steps` |
|---|---|---|
| Default (today) | none | [full, everything] |
| Metadata first on | [metadata, everything] | [full, everything] |
| Secrets | none | [full, `type!=helm.sh/release.v1`], [metadata, `type=helm.sh/release.v1`, cells `Keys`=1] |
| Secrets, metadata first on | [metadata, everything] | [full, `type!=helm.sh/release.v1`], [metadata, `type=helm.sh/release.v1`, cells `Keys`=1] |

The last row differs from the example given to the owner ("[metadata, everything] then [full, non-Helm]"): it lists the Helm Secrets' metadata a second time (about 670 bytes each, 0.6 MB and 75 KB gzipped for 900 of them) so that the first sweep can be retired. The alternative, keeping the first sweep alive for the Helm Secrets, would watch every non-Helm Secret twice for the Store's lifetime.

**Who declares what, and precedence:**

1. **Built-in descriptors** (`internal/resource/builtin.go`) may declare `loadPlan.steps`. Only Secrets do in this step.
2. **Plugin descriptors** may declare `loadPlan` only for a GVR that has no built-in descriptor (the plugin's own CRDs). `MergeDescriptor` (`internal/plugin/columns.go`) already replaces only the columns of a built-in descriptor; it keeps doing that and ignores a plugin's `loadPlan` there, so a plugin cannot make pods load as metadata. A plan is data, never code, so plugins cannot stall anything with it.
3. **Settings** decide `first` and when full steps run (22.9): per cluster override, then global default, then off.
4. **A descriptor may opt a kind out of metadata first** with `loadPlan.metadataFirst: never`, which beats the settings. The built-in Events descriptor does, because 49 % of an event is metadata and its list shows almost nothing from metadata (Type, Reason, Object, Message and Last seen are outside it).
5. **Plans apply only to Stores without a field selector of non-virtual kinds.** Stores keyed with a selector (the events tab's `involvedObject.uid`, single-object Stores) and virtual Sources (Helm releases, port-forwards) always load in one full step: they are small and their consumers want whole objects.

**Validation** (one normative function in `internal/realtime`, used by descriptor loading, plugin loading and the reference Stores): selectors use only `field=value` and `field!=value` terms; a plan with more than one step splits on exactly one field, with one step per `field=value` and at most one step holding `field!=value` for all of those values, which is what makes the steps a partition; constant cells only on metadata steps, at most 16, scalar values; at most 8 steps. A plan that fails validation is replaced by the default and logged once. A step the API server refuses with 400 (a field the kind cannot select on, for example a CRD without `selectableFields`) makes that Store fall back to the default plan, so a wrong plugin plan costs a relist, not a broken list.

**Descriptor form:**

```yaml
loadPlan:
  metadataFirst: never            # optional; default: the settings decide
  steps:
    - fieldSelector: type!=helm.sh/release.v1
    - fieldSelector: type=helm.sh/release.v1
      fidelity: metadata
      cells: {Keys: 1}
```

### 22.4 Steps inside one Store

**Why inside one Store rather than one Store per step.** Every consumer of a kind finds it by `SourceKey`: Coverage, `Stores.Lookup` for object watches, plugin `k8s.watch` through `Store.Subscribe`, export, the Related tab. If each step were its own Store, each of them would need to know plans. Inside one Store the interface stays as it is, the single committer (section 5.1) orders the steps' changes without new locks, and only the Store and its Sources learn about steps.

**Sources and Sinks.** The Store starts one Source per active step, from `SourceFactory(key, step)`, and gives each its own Sink. The reflector Source requests metadata for a metadata step (22.5). Everything a step's Sink does is scoped to that step:

- `BeginReplace` and `EndReplace` open and close the step's own snapshot; `EndReplace` deletes only the objects **of that step** that the snapshot did not deliver. This is the answer to "finishing a snapshot deletes every record the snapshot did not deliver": per step it still does, which keeps the lingering-pod fix (section 1.2) for every step.
- `Delete(uid, resourceVersion)` removes only that step's entry. The Sink gains the resourceVersion of the deletion (the reflector has it from the event; an EndReplace diff passes none), for the rule below.
- The unchanged-resourceVersion shortcut (`sink.Upsert` and `Store.apply`, `internal/realtime/store/sink.go` and `store.go`) compares against **the same step's** entry. Today it compares against the Record whatever produced it, so a full object with the resourceVersion of a metadata Record is skipped, which is the "upgrading is skipped" problem; per step that cannot happen, because the full step has no entry yet.

**Entries and the visible Record.** For each UID the Store keeps one entry per step that currently holds it (normally one; two while the first sweep and a step both hold it, or for a moment while an object moves between steps). (As built, after the final review's S1: the first sweep and a step never both hold a UID the step shows. A step's entry no tombstone hides removes the first sweep's, and the first sweep's later commits of that UID are dropped, so the overlap holds no more than the steady state; `api.go`, "Terms".) Exactly one Record per UID is visible through `Get`, `GetByName`, `Subscribe` and listeners, chosen in this order: higher fidelity first, then a step of `steps` before `first` and before steps of a plan that is being replaced, then the newer resourceVersion. One more rule keeps deletes from resurfacing old states: when a step deletes an object at resourceVersion R, other entries for that UID with a resourceVersion **below** R are hidden (they describe an older state of a deleted object; their own step's delete is on its way). A change of the visible Record is an ordinary Change for listeners (a new `Record.Version`, or a delete when nothing visible remains). Comparing resourceVersions of the same object is what section 5.3 already allows.

**Retiring the first sweep.** Once every step of `steps` has finished its first snapshot (each has loaded or cannot load, as `LoadComplete` counts Stores), the Store stops the first sweep's Source and drops its entries. A UID that only the first sweep holds at that moment is one of two things: deleted before the steps listed (it must go), or created after the steps' lists were taken, with the steps' watches about to deliver it (it must stay). The Store tells them apart by resourceVersion: an entry whose resourceVersion is not above the oldest step list's resourceVersion is deleted at once; a newer one is kept until a step delivers it, every step's watch has passed its resourceVersion (an event or a bookmark), or 60 s have gone by. This compares an object's resourceVersion with a list's, which section 5.3 does not otherwise do; it is valid for etcd-backed kinds (core kinds and CRDs, whose resourceVersions are etcd revisions) and klados gives no first sweep to a kind whose resourceVersions do not parse as integers. Dropping the rule and deleting first-only entries at once would also converge, but a row created during the sweep would disappear and reappear a moment later.

**Relists and reconnects** are per step and need nothing new: each step is an ordinary reflector Source with its own resourceVersion, 410 handling and paging (section 5.5). A relist of one step reconciles that step; the others are untouched. A connection change ends every step's list or watch (section 5.4), and each resumes or relists on its own.

**What runs, when:**

| Plan | While loading | Afterwards |
|---|---|---|
| Default | one full list and watch | one full watch |
| Metadata first | metadata list and watch; then the full list and watch beside it | one full watch (metadata retired) |
| Metadata first, full sweep on demand, no demand yet | metadata list and watch, plus the metadata steps of `steps` | the same, until demand |
| Secrets | full list and watch of non-Helm Secrets, metadata list and watch of Helm Secrets, in parallel | both watches |
| Secrets, metadata first | metadata list and watch of all; then the two steps | the two steps' watches |

A plan with two steps costs one more open watch per Store, not more events: the selectors are disjoint, so every change reaches exactly one watch.

**An object that moves between steps.** For Secrets it cannot: `type` is immutable (`ValidateSecretUpdate` calls `ValidateImmutableField` on it, `pkg/apis/core/validation/validation.go` in kubernetes/kubernetes, checked on master). For plans over a mutable field, the watch cache sends `DELETED` to the watch the object leaves (carrying the event's resourceVersion) and `ADDED` to the watch it enters (`apiserver/pkg/storage/cacher/cache_watcher.go:374-392`), and the two watches deliver in no particular order relative to each other. The rules above make the order irrelevant: if `ADDED` comes first, both steps hold the object and the higher-fidelity or newer entry is shown; when the `DELETED` follows, the other entry remains, and it is not older than the deletion (same resourceVersion), so it stays visible. If `DELETED` comes first, the object disappears for the moment until `ADDED` arrives. An object that moves from a full step into a metadata step becomes a metadata Record, which is correct: the plan says objects of that kind of state are kept as metadata.

**Re-planning** (superseded: started Stores are not re-planned, 22.12 decision 7). A settings or descriptor change that alters a warm Store's plan (`LoadPlans.OnChange`) treats the old steps like a first sweep: they keep running and their entries keep the rows on screen while the new steps load, and they retire by the same rule. No rows vanish because a setting changed, and no relist of the old plan is needed.

**Status** (as built: 22.12 decision 8, with `Details.State` for failing full steps). While a first sweep exists, the Store reports the first sweep's state, `Loaded` and `Expected`: the rows are complete when it is `LIVE`, so `Stores.Lookup`, `LoadComplete` and the existing "syncing N of M" display keep their meaning. The steps' progress is reported separately as **details** (`Status.Details`): `Pending` is the Records only the first sweep holds (they wait for a step), `Loaded` is how many a step has delivered since the steps started, and `OnDemand` says the full steps wait for demand. Without a first sweep, the Store reports the worst state of its steps and sums their `Loaded` and `Expected` (`Expected` 0 when any loading step does not know its size), exactly as a View does over several Stores today, and `Details` is zero. Unlike `Expected` on a cache-served list, details progress is exact: the Store knows how many Records wait.

**Memory and the budget.** While the full sweep runs, an object has two entries, the metadata one (stripped, without `managedFields`: about 450 to 1,300 bytes of stored metadata plus its cells, interned labels and Record overhead) and the full one. At 100k pods that is about 100 to 200 MB more until the first sweep retires. The budget counts both exactly (section 3.3) and its actions are unchanged: evict idle Stores, then rows-only, then refuse with `TOO_LARGE`. A rows-only Store still runs its full steps, because cells need the full objects, and keeps no object bytes for either fidelity. A metadata-only fallback between rows-only and refusal was considered and rejected (22.15).

### 22.5 Metadata requests in klados

- **List** sends `Accept: application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1, application/json`; **watch** sends `…;as=PartialObjectMetadata;…, application/json`. Both stay JSON (section 5.1 keeps protobuf for later), streamed by the existing decoders in `internal/realtime/source/rest.go` and `watch.go`.
- **Items are rewritten before the Sink sees them:** `apiVersion` and `kind` become the kind's own (from discovery, which `RESTAPI` already holds for stamping), so `kind` and `apiVersion` in CEL, export and object watches mean what they always meant; metadata stays as sent (the Store strips `managedFields` and the last-applied annotation as for every object).
- **Fields fixed by the selector are filled in.** Each `field=value` term on a top-level field becomes that field of the metadata object: a Helm step's objects get `type: helm.sh/release.v1`. Those values are facts (the server matched them), not guesses. Nested fields are not filled, because the cell rules of 22.6 work per top-level field and a half-filled `spec` would make every `spec` column look available.
- **A server that ignores the request** (an aggregated API without metadata support) answers with full objects. The Source notices the list or event kind and cuts each object down to `apiVersion`, `kind` and `metadata`, logging it once (`rt.source.page partial=false`), so a metadata step always yields metadata Records and the Store's rules stay simple. Such kinds still pay the full transfer; they are rare and mostly list-only (`POLLING`).
- **Bookmarks** arrive as `PartialObjectMetadata` too and carry the resourceVersion as before. WatchList (`realtime.watchList`, opt-in) with metadata requests should work, since client-go's metadata informers use it, but I have not checked it against an API server.
- **Field selectors from the watch cache.** A `resourceVersion="0"` list with a field selector is filtered by the cacher with the kind's selectable fields, and Secret's `type` is one (`pkg/registry/core/secret/strategy.go`, `SelectableFields`, checked on master). klados's own Helm release Source already lists with `type=helm.sh/release.v1` (`internal/helm/source.go:26-31`).

### 22.6 Cells of a metadata Record

**Which cells can be computed.** The Projector already finds the free identifiers of each CEL expression to declare them (`freeVariables`, `internal/realtime/projection/compile.go:157`), and a plain path's first segment is its identifier; it throws the result away after compiling. It keeps it per evaluator from now on. A cell id is **computable on a metadata Record** when every identifier it reads is `metadata`, `apiVersion`, `kind`, or a top-level field the step filled in. The step's constant cells are used as given. Every other id is `CELL_STATE_PENDING` when a later step will deliver the object in full, and `CELL_STATE_UNAVAILABLE` when none will (a Helm release Secret's plugin columns, for instance).

That rule is deliberately coarse: a column reading `status.readyDisplay` is pending even though an enricher might have computed it from metadata alone, because the Projector does not know what an enricher reads. It is exact for what matters: built-in Name, Namespace, Age and Controlled by (`controllerRef(metadata)`) are computed; Ready, Status, Restarts, Containers, Node and IP of pods are pending; a Secret's Type is computed in a Helm step (filled from the selector) and pending in a first sweep.

**Go enrichers** still run on a metadata object. They read fields that are missing and write defaults (a pod with no container statuses), and the rule above masks every column that could show those defaults, because enrichers only write under `status`. They cost a few microseconds and need no change.

**Plugin enrichers** (the asynchronous executor, section 6.5) are not called for metadata Records: their cells stay pending (or unavailable on a final metadata step), and the Record is queued as usual when a full version of it is committed, which is an ordinary change. A plugin column that reads only `metadata` is no exception, because plugin output lives in the `plugins` identifier, which a metadata Record never has. This keeps plugins from caching output computed on objects they were never meant to see.

**The key count of Helm release Secrets.** Secrets show Keys from `status.dataKeysCount`, which `SecretEnricher` counts from `data`. The column is hidden by default. Helm writes exactly one data key, `release` (`secrets.go:285` in Helm v4.2.0), so the Helm step declares the constant cell `Keys: 1`. If the convention is wrong (some other tool writes a Secret of that type with more keys), the list shows 1 for it; the drawer shows the real keys, because it fetches the object (22.8). I chose a constant cell over writing a fake `data: {release: ""}` into the stored object: the stored object holds only what the server said, and a wrong guess is limited to that one cell. Changing the column to a CEL expression over `data` would not help, since `data` is not in a metadata object, and would change the old list engine, which evaluates the same descriptors.

**Backfills.** A column-set change reprojects metadata Records from their stored metadata objects under the same rules; a rows-only Store relists the steps whose Records lack object bytes.

### 22.7 Sorting, filtering, facets and counts

**Sorting keeps the step 1 rule, extended by one condition.** Today a View applies its sort once, when `LoadComplete` holds over its Coverage and Stores (section 6.8). From now on it also waits while any matching Record has a sort cell that is pending **because the Record is metadata** (the View tracks the count incrementally, as it already tracks sort cells pending for a backfill) and some Store of the View is still loading details (`Details.Pending > 0`, not on demand, and its full steps not refused). Until then rows stay in arrival order; a Record that changes from metadata to full keeps its place (it is a change, not an arrival). Then the sort is applied once, as now, with the hovered or anchored row kept in place by the window anchor (section 10.3).

What that means in practice:

- **The default sort (Age, descending) is computable from metadata**, so with metadata first the list is sorted as soon as the metadata sweep ends, and the full sweep only fills cells in place. No row moves when details arrive.
- **Sorting by a detail column** (Status, Restarts) during the full sweep stays in load order with the "in load order" marker until the full sweep ends, then sorts once. A sort change made during the full sweep is a new View family, created with its Stores `LIVE`; it does not count as settled while its sort cells are pending for details, so it binds in arrival order (`Record.Version` order) and follows the same rule.
- **After the sort has been applied** it never goes back to arrival order (as today). Records whose sort cell is still pending (only possible when details are on demand and never asked for) sort last, which is the existing rule for pending sort cells; but sorting by a detail column is itself a demand (22.9), so that state lasts only until the full sweep has run.

**Filters.** Every structured filter term (name, namespace, label, annotation, owner UID) reads Record fields that metadata provides, so search, saved filters and the Related tab's owner query are exact after the metadata sweep. A CEL filter (`cel:` cell) that reads only metadata is computed; one that reads anything else is pending on metadata Records, which then do not match, and the View reports `SYNCING` with a message ("Filter waits for details: 4,000 of 10,000"), which is the existing rule for pending derived cells, with the progress taken from details. Such a filter is a demand too.

**Facets and counts.** Facets count labels, annotations and namespaces, all metadata: exact once the metadata sweep is complete. A facet or a sum of a cell that needs details counts metadata Records as pending, and is no demand; a filter by such a cell's value is one, like a CEL filter (6.7.1). `total` is exact then too, which is new for large lists: a cache-served list announces no size, so today the count is only known at the end of the full load (section 5.5); with metadata first it is known when the much smaller sweep ends.

### 22.8 Fidelity everywhere else

A Record's fidelity is the first-class property (`Record.Fidelity()`, 22.12: none for a rows-only Record, metadata, or full); consumers that need the whole object look at it.

| Consumer | Full Record | Metadata Record |
|---|---|---|
| List rows | cells | cells per 22.6 |
| Drawer, detail page, terminal (`Objects.Watch` with need full) | served from the covering Store | the covering Store holds the object below need, so a dedicated single-object Store (`metadata.name=<name>`, always full, 22.3 rule 5) is held beside it: one small list and a live watch, which for a Helm release Secret downloads that one payload. Until it answers, `ObjectState` carries the metadata object with `fidelity` = `OBJECT_FIDELITY_METADATA`, never as if it were whole. This is rule (c) of the object-watch change (22.19), unchanged |
| `FetchObjects` (plugin `needsObject` renderers, events tab rows) | the stored object | the metadata object with `FetchedObject.fidelity` = metadata; never an API request per row (a window is up to 500 rows). The frontend's `uid@version` cache refetches when the Record becomes full, because its version changes |
| Export | the stored object | waits for details like the sort does (and is a demand when details are on demand); objects of final metadata steps (Helm release Secrets) are exported as their metadata object with `type`, and counted in the export summary like rows-only objects are today |
| Bulk actions | unchanged | unchanged: they need only UID, namespace and name (section 10.5) |
| Related tab | owner-UID views over child kinds | unchanged: owner references are metadata; cells per 22.6 |
| Wasm `k8s.watch`, frontend `ctx.k8s.watch` (object streams) | object events | object events with a fidelity (Go `ObjectEvent.Fidelity`, proto `ObjectEvent.fidelity`, and a `partial: true` field on the Wasm event envelope, never inside the object); the upgrade is an ordinary `MODIFIED`. A plugin that needs whole objects ignores partial events. Plugins keep receiving every object of the kind, including Helm release Secrets, which they could not use the payload of anyway (values are blanked, section 5.3) |
| Old list engine (setting off) | unchanged | not reached: plans exist only in the realtime engine; the descriptor's new `loadPlan` field is ignored by the old path |

A full fetch on demand therefore happens in exactly two places: an object watch on a metadata Record (the drawer, the detail page), and the full steps when details are on demand and something asks for them (22.9). Nothing fetches per row.

**Fitting the object-watch change.** That change (22.19) already plans for this step: `Objects.Watch` takes the fidelity the client needs, a dedicated single-object Store is held while the covering Store "holds the object below need (rows-only, a metadata-only Store)", and `Current` prefers the higher fidelity, then the newer resourceVersion of the object, which is the same order as this design's visible-Record rule (22.4). Nothing in it needs to change; this step only makes `Record.Fidelity()` able to return metadata.

### 22.9 Settings, demand, and what the user sees

**Settings** (config JSON, read through `Config.RealtimeSettings`, following the `ClusterPrefs` pattern of pointer overrides resolved per context):

| Field | Values | Default |
|---|---|---|
| `realtime.loading.metadataFirst` | `true`, `false` | `false` |
| `realtime.loading.fullSweep` | `always`, `onDemand` | `always` |
| `clusters.<context>.realtime.loading.metadataFirst` | unset (inherit), `true`, `false` | unset |
| `clusters.<context>.realtime.loading.fullSweep` | unset, `always`, `onDemand` | unset |

The global pair gets a `ConfigService` setter; the per-cluster pair rides the existing `SetClusterPrefs`. `fullSweep` matters only with metadata first: without a first sweep the steps are the rows and always run. A change reaches warm Stores of the affected contexts at once (re-planning, 22.4). The UI: two controls in General settings next to the new list engine switch, and the same two in each cluster's settings with "inherit" as the first choice.

**On demand: what counts as demand.** With `fullSweep: onDemand` the Store stops after the metadata sweep plus the metadata steps of its plan. Its full steps start, once, for the whole Store, when any of these happens:

1. The user clicks "Load details" in the list header (new `LoadDetails{view_id}` client message).
2. A View sorts by, or CEL-filters on, a cell that is pending because Records are metadata (the View asks its Stores; without this a sort by Status would never apply).
3. An export of a View over the Store.

Not demand: scrolling, opening the drawer (a single-object Store, 22.8), bulk actions, the Related tab, `FetchObjects`, plugin columns. Once started, the full steps keep running for the Store's lifetime (until its grace ends or it is evicted), like any Store's Source. Demand per visible window (fetch only the rows on screen) was considered and left for later (22.15).

**When the engine declines the second sweep by itself.** Under `always` it does not decline it, except where nothing could be filled: a Store refused by the budget (`TOO_LARGE`) runs no step at all. An API server that pushes back (429, Priority and Fairness rejections) delays the full sweep with the reflector's backoff, it does not cancel it. I considered an automatic rule (skip the full sweep above N objects, or when the metadata sweep took longer than T) and left it out: the owner decided the default is "always", and an automatic decline would make a list's columns depend on cluster size without the user choosing it. Q4 asks whether the owner wants an `auto` value.

**Rows-only mode and the too-large refusal** need no new states: rows-only keeps cells for both fidelities and no bytes (the drawer then fetches, as today); `TOO_LARGE` refuses the Store before any step runs. Metadata Records count against the budget like any other.

**What the list header shows**, extending section 10.3:

| Phase | State | Status chip | Cells not yet known | Sort marker |
|---|---|---|---|---|
| Metadata sweep running | `SYNCING` | "Syncing 3,000 objects…" (or "of N" when known), as today | shimmer placeholder (pending) | "in load order", as today |
| Full sweep running | `LIVE` (rows complete: not dimmed, the empty message works) | "Loading details 4,000 of 10,000" with the progress bar, from `details_loaded` and `details_pending` (exact) | shimmer placeholder | "in load order" only if the sort column needs details; otherwise sorted |
| Full sweep on demand, not asked for | `LIVE` | "Details not loaded" with a "Load details" button | "–" (muted, tooltip "Details not loaded") | sorted if the sort column is metadata; a sort by a detail column starts the sweep |
| Final metadata step (Helm release Secrets) | `LIVE` | nothing extra | `UNAVAILABLE` as today: "–" | sorted |
| Done | `LIVE` | as today | values | "sorted by <column>" flash once if the sort was deferred |

The native client says the same in the same words (`internal/ui/list/status.go`), but its placeholder does not shimmer, as an animation would draw frames all the time.

Details progress goes out with the same once-a-second limit as `synced`, and the end of details (`details_pending` reaching 0) is sent like `LIVE`: only after a WindowState computed after it, so the chip never says "done" over rows that still shimmer (section 7.8, "Statuses never overtake their rows").

### 22.10 Secrets

**The plan** is the Secrets row of the table in 22.3. With it, the owner's 1,159 Secrets load roughly as follows. The split between Helm and other Secrets on that cluster is not known; assuming about 300 non-Helm Secrets averaging 3 KB (Opaque, TLS, service-account tokens) and about 860 Helm release Secrets averaging 72 KB (which gives the 63 MB observed), the list moves about 0.9 MB in full plus 0.6 MB of metadata, roughly 0.6 MB gzipped (TLS keys do not compress), against 45 MB gzipped today: 50 to 75 times less, which at the transfer rate the owner saw is well under a second after the first byte. The two steps run in parallel and both are cache-served lists, so neither waits for the other. This is an estimate from the sizes in 22.2, not a measurement on that cluster.

**What a Helm release Secret's row shows:** Name, Namespace, Age (metadata), Type (filled from the selector, a fact), Keys (1, by convention). Labels show Helm's `name`, `owner`, `status`, `version` and `createdAt` or `modifiedAt` (`secrets.go:174, 205, 263-266`), so a search for `label:owner=helm` or `label:status=failed` works on the list. Nothing is pending on these rows, and nothing waits for a second sweep.

**The drawer of a Helm release Secret** shows, from the single-object Store, the real object: its keys (the one `release` key, values blanked as for every Secret in the cache). Showing a value goes through whatever the Secret panel does for values today, unchanged. Opening it downloads that one Secret's payload, once, and keeps it current while the drawer is open.

**When the key-count convention is wrong**, see 22.6: one hidden cell shows 1 and the drawer shows the truth. A cheaper cross-check exists (the `f:data` keys inside `managedFields`, read before stripping), and I did not use it: any client can clear `managedFields`, so it would be a second convention, not a fact.

**The Helm releases view** (`internal/helm/source.go`, GVR `helm.v1.releases`, the descriptor's) runs its own reflector over `type=helm.sh/release.v1` Secrets in full and decodes every payload, so it downloads those 60 MB again, for every revision of every release (Helm keeps ten by default). Listing it from labels alone would give release name, namespace, revision, status and modification time, but not chart, chart version, app version or deployment time, which are its columns today and live only in the payload. Recommendation: **a later step, not this one**, as "list release Secrets as metadata, group revisions by the `name` and `version` labels, and fetch the payload of only the newest revision of each release, again when a new revision appears". That keeps the view's columns, cuts the payloads by the revision count (about ten times), and reuses this step's metadata Sources; chart columns are pending per release until its fetch lands. It is separate because it is a different Source with its own fetch scheduling and rate-limit concerns, it changes the view's loading behaviour, and nothing in this step depends on it. Q5 asks whether the owner prefers the labels-only variant (no payload until a release is opened, no chart columns in the list).

### 22.11 Load on the API server, and total cost

| Plan | API work for a cold load, compared with today |
|---|---|
| Secrets plan | far less: non-Helm Secrets as today, Helm release Secrets at 0.2 to 2 % of their bytes; one more watch per Secrets Store, no more events |
| Metadata first, pods | +23 to 44 % bytes serialised, gzipped and sent; one more LIST per Store per cold load; two watches during the full sweep, one afterwards |
| Metadata first, deployments | +36 to 71 % |
| Metadata first, ConfigMaps and CRDs with large bodies | +1 to 15 % |
| Metadata first, events | none (the descriptor opts out) |

The server's cost of a cache-served list has a per-object part (walking the watch cache, applying the selector), paid once per sweep, and a per-byte part (serialising, compressing, sending), which dominates for large kinds and is what the ratios above measure. Relists after a 410 and reconnects cost one list per step, and the first sweep is gone by then. In steady state a metadata-first Store is exactly today's single full watch.

Two-sweep plans add at most one list of the kind's metadata per cold load, and at most one extra watch while the full sweep runs; they never run sweeps repeatedly. The engine declines nothing by itself (22.9); the costs are why `metadataFirst` defaults to off and why events opt out.

### 22.12 Contract changes (the contract-first task)

**As built (task 1).** The normative text is the package comment of `internal/realtime/api.go` ("Load plans"), the doc comments of `internal/realtime/plan.go`, `store.go` (`SourceFactory`, `Sink`, `Store.Upgrade`, `Record.MetadataOnly`, `Projector.Project`), `view.go` (`View`, `View.Upgrade`, `WindowResult.Provisional`, `Status.Details`) and `objects.go` (`Record.Fidelity`, `ObjectEvent.Fidelity`). This section summarises them; where the two differ, the code wins.

**Go, `internal/realtime/plan.go`** (new):

```go
type LoadStep struct {
	FieldSelector string          // ANDed with the key's; field=value and field!=value terms only
	Fidelity      Fidelity        // FidelityFull or FidelityMetadata
	Cells         map[string]Cell // metadata steps only: constant cells by column id (also answer sort:<id>)
}
func (s LoadStep) Equal(o LoadStep) bool

type FullSweep uint8 // FullSweepAlways, FullSweepOnDemand, FullSweepAuto (Q4)
const AutoFullSweepLimit = 50_000

type LoadPlan struct {
	First     *LoadStep  // LoadStep{Fidelity: FidelityMetadata}; nil without metadata first
	Steps     []LoadStep // the steady state; a partition of the kind
	FullSweep FullSweep  // FullSweepAlways without First
}
func DefaultPlan() LoadPlan
func (p LoadPlan) Equal(q LoadPlan) bool
func (p LoadPlan) IsDefault() bool
const MaxLoadSteps, MaxStepCells = 8, 16
const RetireTimeout = 60 * time.Second

type LoadPlans interface {
	Plan(context, gvr string) LoadPlan
	OnChange(fn func(context string)) (cancel func()) // "" means every context
}

func ValidatePlan(p LoadPlan) error
func SelectorFills(sel string) map[string]string
func PartialFor(step LoadStep, upgrades bool) *Partial // nil for a full step; upgrades for First only
func CompareResourceVersions(a, b string) int        // unparsable compare equal
func StepDone(SourceState) bool                       // LoadComplete's classification, per step
func CombineSteps(steps, last []Status) Status        // a Store's status over several steps

type Partial struct {
	Fields   []string        // top-level fields filled besides apiVersion, kind and metadata
	Cells    map[string]Cell // the step's constant cells
	Upgrades bool            // a later step delivers the object in full: Pending, else Unavailable
}

type Details struct {
	Pending  int64       // visible Records no step of Steps holds yet
	Loaded   int64       // visible Records a step of Steps holds
	OnDemand bool        // full steps wait for Store.Upgrade
	State    SourceState // trouble of started full steps not done; zero while they load as usual
	Message  string
}
func DetailsProgress(stores []Status) Details    // summed; OnDemand only from Stores with Pending > 0; worst State
func Settles(cov CoverageState, stores []Status, sortPendingForDetails int) bool

type StepRole uint8 // RoleStep, RoleFirst
type Entry struct {
	Role            StepRole
	Fidelity        Fidelity // the step's, also in rows-only mode
	ResourceVersion string
	Seq             uint64   // start order of the step, last tie-break
	Hidden          bool     // a tombstone above ResourceVersion
}
func Visible(entries []Entry) int // index of the shown entry, -1 for none
```

**Changed signatures and fields:** `SourceFactory func(key SourceKey, step LoadStep) (Source, error)`; `Sink.Delete(uid, resourceVersion string)`; `Record.MetadataOnly` and `Record.Fidelity()` returning metadata for it; `Status.Details`; `Store.Upgrade()`; `View.Upgrade()`; `ObjectEvent.Fidelity`; `Projector.Project(contextName, gvr string, cols *ColumnSet, obj *unstructured.Unstructured, partial *Partial) []Cell` and `StatsProjector.ProjectWithStats(..., partial *Partial, st *ProjectStats)`, nil for full objects.

**Proto, `realtime.proto`** (additive, behind `Welcome.features` "load_details"): `ViewStatus.details_pending = 9`, `details_loaded = 10` (uint32), `details_on_demand = 11`, `details_state = 12` (`SourceState`), `details_message = 13`; `ClientMessage.load_details = 17` (`LoadDetails{view_id}`, unknown ids ignored); `FetchedObject.fidelity = 7` and `ObjectEvent.fidelity = 6`, both `ObjectFidelity` (the enum and `ObjectState.fidelity = 11` came with the object-watch change, which merged before task 1). An older client never sends `LoadDetails` and ignores the new fields; an older server sends none of them, and the frontend reads `UNSPECIFIED` as `FULL` when bytes are present.

`Row.fidelity = 7` (`ObjectFidelity`, added in the frontend review): `METADATA` for a row whose Record is metadata only, unset otherwise. A `CELL_STATE_PENDING` cell alone cannot tell "waits for details" from "waits for a plugin enricher or a backfill", so without it the list would either mislabel those cells or drop the shimmer and "not loaded" placeholder of 22.9; full rows cost no bytes, and the upgrade changes `version`, which resends the row without it. A server that does not send it gets the neutral pending marker on every row.

**Descriptor and config** (types only; task 4 gives them behaviour): `resource.Descriptor.LoadPlan *LoadPlanSpec` (`loadPlan`: `metadataFirst` = `resource.LoadPlanNever` or empty, `steps[]` of `fieldSelector`, `fidelity` "full"/"metadata", `cells` map of scalars); `config.RealtimeConfig.Loading` and `config.ClusterPrefs.Realtime.Loading`, both `config.LoadingConfig{MetadataFirst *bool; FullSweep string}` with `config.FullSweepAlways`, `FullSweepOnDemand`, `FullSweepAuto`; `store.Config.Plans`, `RetireTimeout`, `AutoLimit` (fields only, not read yet).

**Decisions made while writing the contract (task 1).** Each is in the code comments as well.

1. **`auto` (Q4)** replaces the drafted `OnDemand bool` with `LoadPlan.FullSweep`: `FullSweepAuto` behaves as always unless the Store holds more than `AutoFullSweepLimit` (50,000) visible Records when its first sweep has loaded, then as on demand. Decided once per Store, at that moment (one threshold definition, used in `plan.go` and `api.go`).
2. **Order of steps.** Without First every step starts with the Store. With First, First starts alone; once it has **loaded** (LIVE, POLLING, RELISTING; latched) the metadata steps of `Steps` start, and the full steps too unless the plan waits for demand. A First that cannot load (FORBIDDEN, UNSUPPORTED) starts nothing: it is the Store's status, so a cluster-wide 403 still reaches the namespace fallback, and no step wastes a refused list. An `Upgrade` before First has loaded is remembered, so the two sweeps never list at the same time (22.15, last item).
3. **Tombstones** (the "delete at R" rule made precise). A tombstone hides entries of the UID below it **also when they are committed later**, which is what stops a lagging step's older list from bringing a deleted object back. It is dropped once no entry of its UID remains and either the Store has a single step, every other running step's watermark (highest resourceVersion it delivered: lists, objects, deletes) has reached it, or it was recorded `RetireTimeout` ago and no running step whose watermark is below it still has a snapshot open (from BeginReplace to EndReplace, or to a status saying the list failed: its retry lists from after the delete, the third review round's N10; the same bound on how far one watching step lags another that retirement assumes; a list delivers the states of its start however long it runs, so a step that is listing holds the tombstone: the final review's S3). With one step it is dropped at once, so the default plan behaves exactly as before. EndReplace diffs and deletes without a resourceVersion record none: a diff deletion's RV is unknown, and the list's RV would hide the destination entry of an object that moved. **Departure from 22.4:** there is no bookmark path (no new Sink method), so watermarks move only with lists, objects and deletes. In a quiet partition (the two-step Secrets plan without First) a delete's tombstone lives until the other step delivers something newer or `RetireTimeout` passes: at most one per UID deleted in the last `RetireTimeout`, a few dozen bytes each (the final review's S2 found them unbounded while a Helm step stays quiet; the timeout was added for it); kept entries of a retired First fall back to `RetireTimeout` the same way. A tombstone whose UID still has (hidden) entries is not dropped by the timeout: those entries' own deletes are on their way.
4. **Names across steps.** "Same name, new UID replaces the old one" stays as it was within one step. Across steps the newer resourceVersion wins. Either way the loser's entries are dropped and it gets a tombstone at the winner's RV (dropped at once with one step), so a lagging step cannot hand a recreated name back to the deleted UID (a StatefulSet pod recreated during a metadata-first load), not even after the winner is deleted too.
5. **Versions.** When an older entry becomes visible again (the full step deletes, the first sweep's entry remains), the Store republishes it as a copy with a fresh `NextVersion`, so per-UID Versions keep rising for listeners and the client's `uid@version` caches.
6. **Retirement.** One rule replaces the two clauses of 22.4: a first-only entry survives retirement only while some step's watermark is below its RV; it is dropped when a step delivers the UID, when every step's watermark passes it, or after `RetireTimeout`. Retirement waits for every step of `Steps`, including on-demand ones not yet started: an on-demand Store keeps its first sweep until demand. Kept entries keep their PENDING cells while Details are already zero; a detail sort that has settled sorts them last until a step delivers them.
7. **No re-planning of started Stores** (the owner's decision on review item S11, replacing 22.4's "Re-planning"). A Store keeps the plan it started with. After `LoadPlans.OnChange` it asks `Plan` again: different `Steps` (a descriptor change, a plugin reload) restart it, one relist with its rows dropped and listed again; otherwise, when its full steps wait for demand and the new plan has no First or says `always`, it upgrades itself. Turning metadata first on, or choosing on demand or auto, affects only Stores started afterwards. This removes `RoleRetiring`, the status over retiring steps and kept entries of replaced plans.
8. **Status.** With First: First's status, and `Details.State`/`Message` say how the steps fare: the worst state among started steps of `Steps`, full or metadata, that are not done (LIVE, POLLING, RELISTING are done), unless they load as usual (SYNCING, UNSPECIFIED); so a list that keeps failing (a full step, or the Helm metadata step holding Helm Secrets pending) under a LIVE first sweep reaches the client (`ViewStatus.details_state`, `details_message`). Without First: `CombineSteps` over `Steps` (worst state, progress as `LoadProgress` with per-step last progress, so a finished step counts at its size). `Status()` is exact at every commit; listeners may get Details-only changes coalesced, so a delivered status may trail its changes but never count one not yet delivered; the last one delivered at idle equals `Status()`; `OnDemand` and `Details.State` changes and `Pending` reaching 0 are delivered after their batch.
9. **The 400 signal.** A Source reports a request the API server refused as malformed (HTTP 400) as `StateInvalidQuery` (task 2 changes the reflector, which reports `ERROR` today). A refused step of a non-default plan restarts the Store by `DefaultPlan` (no First), kept until it stops whatever `OnChange` brings; a step that had loaded and is refused on a relist (a CRD whose `selectableFields` were removed) does the same, its rows dropped and relisted. With the default plan the state passes through, so the one visible change for a Store without a plan is `INVALID_QUERY` instead of `ERROR` for a request that can never succeed. **A behaviour change outside load plans** (as built, recorded after the final review's N3): every Store, also those keyed with a field selector (the events tab's `involvedObject.uid`, single-object Stores), used to retry a 400 with backoff as `ERROR`; its reflector now reports `INVALID_QUERY` with the server's message and waits for a connection change, like a 403. What the user sees: the events tab shows the message in place of the list (`LiveEventsPanel`, a blocking status); the drawer has no case for it (`object-store.svelte.ts` `statusOf` falls through to "Not found"), which a follow-up should map like `ERROR`. Neither key can draw a 400 from a conforming API server (`involvedObject.uid` and `metadata.name` are selectable on every kind they are used for), so this is a guard, not a path users meet. The resourceVersion guard (S1) uses the same restart: a Store with more than one step that is handed an object whose resourceVersion does not parse restarts by `DefaultPlan`, because names, tombstones and retirement compare resourceVersions of different objects, valid only for etcd revisions.
10. **Partitions.** A plan with several steps must have exactly one `F!=v1,F!=v2,…` step excluding exactly the values of the `F=v` steps; without it objects of other values would never load. A single step has no selector.
11. **`Provisional`.** A View whose sort cells are pending for details reports `Provisional` until it settles, even when arrival order happens to equal the order those state cells give (all ties, by UID). Otherwise the list header would say "sorted" over an order that is about to change.
12. **Settling.** Only matching Records count towards `sortPendingForDetails`; once the last of them is full the View may settle before the step's `EndReplace`. While any is pending, every Store with `Details.Pending > 0` holds the sort back, also one whose details wait for demand: a sort on a pending cell is demand, so the wait is the full sweep's, and applying the sort earlier would move every row as details arrive (review item B1; the first version exempted on-demand Stores).
13. **Demand.** A View calls `Upgrade` on Stores reporting `Details.OnDemand` while a sort or CEL cell of its own is pending for details, and after that (or after `View.Upgrade`) also on every Store a later Coverage change binds. `Store.Upgrade` may be called from any goroutine, inside its own callbacks too, and takes effect asynchronously. Plugin columns count like any other: 22.9's "not demand" means rendering them, not sorting or filtering by them. Callers log the reason (`rt.view.upgrade reason=sort|filter|button|export`, the Session, export); `Upgrade` takes none.
14. **View details** are Store-wide (`DetailsProgress` of the Stores), not filtered to the View's rows: the chip's "4,000 of 10,000" counts the kind.
15. **Projector rule order** on a metadata object: a constant cell (for `C` or `sort:C`), else evaluate when every free identifier is `metadata`, `apiVersion`, `kind` or a filled field and the id is not a plugin column, else `PENDING`/`UNAVAILABLE`. An id reading nothing from the object (the fake's `gen`) is computable.
16. **Debug log.** Sources need no step index in their signature: the Store attaches `step` (`first`, `0`, `1`, …) to the ctx logger it runs each step's Source with, so `rt.source.*` lines carry it (22.13).
17. **Test knobs in `StoresDeps`:** `Plans`, `RetireTimeout`, `AutoLimit`, `RowsOnly` (start every Store rows-only). Real Stores must honour them in their suite constructors.
18. **Recorded without a change:** the Objects case is its own entry point, `RunLoadPlanObjectsConformance`; a plan whose only step is a metadata step (no First) is valid and loads the whole kind as metadata; clients do not announce features, so an older serve-mode client receives metadata `FetchedObject`s for Helm release Secrets without reading their fidelity (desktop builds ship client and server together); an unknown `fullSweep` string is unset; a descriptor's integral constant cell becomes an `IntCell`.
19. **Restarts, recorded** (review re-check R7 to R9, no behaviour change). A restart publishes a delete for every live object to every listener, object watches served from the Store and plugin `k8s.watch` streams included, then the relist adds them again; a drawer may briefly show the object as missing. (As built, task 7: it shows it as loading, not missing. While the restarted covering Store is SYNCING the object watch acquires a single-object Store; until that answers, the watch can report `exists` false under a loading state, which `ObjectStore` shows as syncing over the last known object, never as deleted (`TestObjectWatchFromTheCoveringStoreSurvivesARestart`; most runs see no gap at all). List listeners and plugin object streams do get the deletes.) The triggers are rare (a change of a started Store's steps, a refused step, an unparsable resourceVersion). Task 7 documents it in `PLUGIN_ARCHITECTURE.md`. After a restart the budget mode (rows-only, `TOO_LARGE`) is decided again as for a newly acquired Store: the entries it was counted for are gone, and keeping the mode would leave a Store rows-only that no longer holds anything. A fallback to `DefaultPlan` lasts until the Store stops, so after a grace eviction each cold load repeats the refused request (or meets the first unparsable object) once before falling back; harmless, one request per cold load.

### 22.13 Debug log additions (section 21)

- `rt.source.*` lines gain `step` (index, or `first`) and `fidelity`; `rt.source.page` gains `partial` (the server honoured the metadata request).
- `rt.load` is logged per step, with `step`, `fidelity` and `selector`, so a Secrets load shows two lines whose `wire_bytes` can be compared.
- New `rt.store.plan`: the plan a Store starts or restarts with (`first`, `steps`, `on_demand`, `reason`: `start`, `steps_changed`, `fallback_400`, `fallback_rv`); the Store knows these, not whether a settings or descriptor change caused `OnChange`.
- New `rt.store.retire`: the first sweep retired, with `dropped` (deleted at once), `kept_newer`, `expired` (kept entries that timed out), `retire_ms` (since the steps started).
- New `rt.store.upgrade`: full steps started on demand (no reason: `Store.Upgrade` takes none). The callers log why: `rt.view.upgrade reason=sort|filter|button|export` in the View, the Session for `LoadDetails`, export.
- `rt.store.status` gains `details_pending`, `details_loaded`, `details_on_demand`, `details_state`; `rt.view.rebuild cause=settle` gains `waited_for_details`.
- Frontend: `rt.fe.view.details` when details complete (`details_ms` since open), and the totals gain `details_updates` and `details_disturbed` (windows applied while details loaded, and those that moved visible rows; the goal is 0).

### 22.14 Testing

**The fake cluster** (`internal/realtime/synthetic`, `--fake-cluster`) needs:

- Secrets: keys `secrets` (Opaque and TLS, mixed) and `helm_secrets`, `helm_payload_kb` (release payloads shaped as in 22.2), with Helm's labels.
- Field selectors `type=` and `type!=` on Secrets (today it knows `metadata.name`, `metadata.namespace`, `spec.nodeName`, `involvedObject.uid`, equality only).
- Metadata responses: honour `as=PartialObjectMetadataList` on lists and `as=PartialObjectMetadata` on watches (events and bookmarks), with `managedFields` as generated; and a key `partial=false` that ignores the request and returns full objects, as some aggregated servers do.
- A counter of payload bytes served per request kind, so tests can assert that a Secrets list never served a Helm payload.

**Conformance cases** (new entry points, so that implementations opt in when they are ready and the gate stays green between waves: `RunLoadPlanStoresConformance`, `RunLoadPlanViewsConformance`, `RunPartialProjectorConformance`, and `RunLoadPlanObjectsConformance` for the Objects case; the reference implementations pass all of them in the contract task). Stores, with scripted per-step Sources:

1. A step's `EndReplace` deletes only that step's objects; another step's are untouched.
2. A step's `Delete` of a UID another step holds removes only its own entry.
3. An object moving between steps ends up shown exactly once in all four orders of `DELETED`/`ADDED`, and after a move there and back with the two watches interleaved adversarially.
4. A delete at resourceVersion R hides other entries of that UID below R, and only those.
5. A full entry with the same resourceVersion as a metadata Record replaces it (new `Version`, `Fidelity()` full): the "upgrade is skipped" case.
6. Retirement: first-only entries not newer than the oldest step list are deleted when the steps have loaded; newer ones survive until delivered, passed by a watch, or timed out.
7. Relisting one step leaves the others alone; a reconnect resumes every step.
8. Status: `LIVE` when the first sweep is, details progress exact and monotone, details zero afterwards; statuses still never overtake their changes, per step.
9. On demand: full steps start only after `Upgrade`, once, idempotently; metadata steps of the plan start at once.
10. Plan changes: settings reach a started Store only as an Upgrade; a change of its steps restarts it (as built; 22.12 decision 7).
11. A step answered with 400 falls back to the default plan.
12. Stores keyed with a field selector ignore plans.
13. Rows-only with metadata Records.

Projector: identifier analysis for plain paths, CEL with free and bound identifiers, filled fields, constant cells, plugin columns (`plugins` never available), `PENDING` against `UNAVAILABLE` by `Upgrades`, backfill of metadata Records after a column-set change.

Views: the default sort on a metadata column settles when the metadata sweep ends; a sort by a detail column stays in arrival order until details complete, then rebuilds once; a sort change during the full sweep binds in arrival order and settles with it; upgrades keep their place; a CEL filter on a detail column excludes metadata Records, reports `SYNCING` with details progress and calls `Upgrade` on demand Stores; facets and total are exact from metadata; `DetailsProgress` across several Stores.

Objects: a metadata Record in a warm Store is served from a single-object Store; a full Record from the warm Store, as today.

Session: the new `ViewStatus` fields, `LoadDetails`, metadata fidelity on `ObjectState`, `FetchedObject` and `ObjectEvent`, the "details done after the rows" ordering.

**Browser checks** (`e2e/browser.mjs`, a new group `plans` against the fake cluster with `ttfb_ms` and `bytes_per_s`): the Secrets list with `secrets=300,helm_secrets=900,helm_payload_kb=50` reaches live without payload bytes served and shows Type for Helm rows; with metadata first and `pods=1500`, rows complete before details, cells shimmer and fill, `loading_disturbed` and `details_disturbed` are 0, `resorts` is at most 1, the hovered row stays put while details fill and when a deferred sort applies; with `fullSweep: onDemand`, "Load details" starts the sweep and a sort by Status does too; the drawer of a Helm release Secret shows its `release` key.

**Load test** (`mise run load:realtime`, new profiles): 100k pods with metadata first, reporting time to rows live, time to details complete, wire bytes of each sweep and peak heap during the overlap, and failing if heap per object after retirement regresses by more than 20 % against the single-sweep figure or if any first-sweep entry survives retirement; 10k Helm release Secrets with 50 KB payloads plus 2k other Secrets, failing if the list's wire bytes exceed 2 % of the full list's (a regression that downloads payloads again fails loudly).

### 22.15 Alternatives considered and rejected

- **One Store per step, merged by Coverage and Views** (they already merge several namespace Stores). Every consumer that finds a kind by key (object watches, plugin watches, export, Related) would have to learn plans, and a UID could legitimately be in two Stores at once, which Views key out today.
- **A free-form ordered list of steps where later steps override earlier ones** (22.3). Keeps earlier sweeps alive and doubles watches and entries for the overlap.
- **The Kubernetes Table API for the first sweep.** Rejected by the owner for lists (columns must stay plugin-extensible); it would also cost more per object than metadata for most kinds.
- **Writing a fake `data: {release: ""}` into Helm Secrets' metadata objects** so the existing enricher counts one key: the cache would hold a guess as if the server had said it (22.6).
- **A metadata-only budget mode between rows-only and `TOO_LARGE`**: a metadata Record is not much smaller than a rows-only Record (both keep identity, labels and a cell per column; rows-only measured about 1.7 KB per pod in section 19), so it would buy little room and cost every detail column.
- **Upgrading only the visible window on demand** (GET each visible row, refetch when the metadata watch shows a new resourceVersion): the best "on demand" for million-object lists, but per-row GETs need their own rate limiting and staleness rules. Worth a later step if on demand turns out to be used.
- **An adaptive per-kind choice of metadata first** (learn each kind's metadata-to-full ratio from earlier sweeps): more machinery than a descriptor opt-out for the one kind where it clearly does not pay (events).
- **Running both sweeps at once**: they compete for the same link, so the row set would arrive later, which defeats the purpose.

### 22.16 Risks and what I am least sure of

1. **Three rules compare resourceVersions of different objects:** retirement (an object's against a list's and other steps' watermarks), tombstone dropping (one UID's delete against other steps' watermarks) and names across steps (two UIDs' versions). Right for etcd-backed kinds. A Store with several steps restarts by `DefaultPlan` when it sees a version that does not parse (22.12, decision 9). If a kind parses but its versions are not etcd revisions (an aggregated server that happens to use integers, per-object counters), retirement could delete a just-created row for up to the 60 s fallback, a name could go to the wrong UID until the next event, and a tombstone could linger. Low likelihood, visible but self-healing.
2. **The settle extension can keep a list in load order for the whole full sweep** when the user sorts by a detail column: at 100k pods on a slow link that is tens of seconds of "in load order". It is the honest consequence of "rows must not move"; the marker says why.
3. **Synthetic gzip ratios** are optimistic for repetitive objects (22.2); the pod figures are given as a range for that reason. Real ratios should be read from `rt.load` lines on the owner's clusters before deciding defaults.
4. **The Secrets estimate** (50 to 75 times less) assumes a Helm and non-Helm split that I do not know for the owner's cluster.
5. **WatchList with metadata requests** is unverified (22.5); it is opt-in and off.
6. **The cell rule masks columns an enricher could have computed from metadata.** No built-in column is affected that I found, but plugin descriptors replacing built-in columns could see more pending cells than they expect.
7. **Plugins and `partial` object events** are a new thing for plugin authors to handle; the alternative (hiding metadata objects from plugin watches) would hide Helm release Secrets from them entirely.

### 22.17 Questions for the owner

These change the design; nothing here assumes the answers.

**Answered by the owner on 2026-11-30 ("all as recommended"); each answer is the recommendation put to them:**

- **Q1:** yes, Helm release Secrets are loaded as metadata only.
- **Q2:** the Keys column shows 1 for Helm release Secrets by convention; the drawer shows the real value.
- **Q3:** demand for `fullSweep: onDemand` is the "Load details" button, sorting or filtering by a detail column, and export. Opening the drawer is not demand; it fetches the one object.
- **Q4:** add `auto` as a third value the user can choose (the engine skips the full sweep by itself on very large kinds). It is not the default; the default stays "always".
- **Q5:** the Helm releases view is left as it is in this step.
- **Q6:** metadata first is off by default, a setting with a global default and a per-cluster override; Events opt out.
- **Q7:** yes, plugin `k8s.watch` events may carry a `partial` flag (additive SDK change).

- **Q1.** Do you confirm Helm release Secrets as metadata only (22.10), rather than your original two full steps (non-Helm first, then Helm)? With two full steps the Helm payloads are still downloaded, just later.
- **Q2.** Is the Keys convention for Helm release Secrets (a constant 1, the drawer shows the truth) acceptable, or should that hidden column be blank for them instead?
- **Q3.** Does "demand" for `fullSweep: onDemand` match what you meant (the "Load details" button, sorting or filtering by a detail column, export), and should opening the drawer stay out of it?
- **Q4.** Should the engine ever decline the full sweep by itself, as a third value `auto` (for example above 50,000 objects of a kind), or is "always unless refused" right?
- **Q5.** For the Helm releases view: newest revision's payload per release in a later step (keeps the chart columns), labels only with payload on open (no chart columns in the list), or leave it as it is?
- **Q6.** Should metadata first be off by default with events opted out, as proposed, or on by default for the kinds where 22.2 shows it nearly free (ConfigMaps, CRDs with large bodies)?
- **Q7.** May plugins add a `partial` flag to the events their `k8s.watch` receives (an additive SDK change), or must plugin watches see only whole objects, which would hide Helm release Secrets from them?

### 22.18 Implementation plan

Seven coarse tasks in four waves. Task 1 runs alone and fixes every interface the parallel tasks build against; the others own disjoint files.

| # | Task | Files | Depends on | Wave |
|---|---|---|---|---|
| 1 | **Contract and references.** Everything in 22.12; reference implementations in `realtimetest` (`RefStores` with steps, visible-Record rule, retirement, `Upgrade` and details; scripted `Projector` honouring `Partial`; reference Views with the settle extension; `Sources` keyed by step); the new conformance entry points and cases of 22.14, passing on the references; mechanical updates so everything compiles and every existing suite passes (`Project(…, nil)`, `Sink.Delete(uid, "")`, factories ignoring a full default step). | `internal/realtime/*.go`, `internal/realtime/realtimetest/`, `proto/klados/v1/realtime.proto`, call-site signature fixes only elsewhere | none | 1 (alone) |
| 2 | **Stores and Sources.** Steps inside a Store, per-step Sinks and snapshots, visible-Record rule, retirement, restarts on plan changes and the resourceVersion guard, details status, `Upgrade`, budget interplay, 400 fallback; metadata requests, item rewriting, selector fills, full-response fallback, step selectors in `RESTAPI`; object watches on metadata Records; debug lines. Passes the new Stores and Objects cases. | `internal/realtime/store/`, `internal/realtime/source/` | 1 | 2 |
| 3 | **Projection, Views, plugin enrichment.** Identifier analysis kept per evaluator, partial projection, constant cells; the settle extension, details aggregation into View status, demand from sort and CEL filters, `View.Upgrade`; plugin executor skips metadata Records, `partial` on Wasm watch events. Passes the new Projector and Views cases. | `internal/realtime/projection/`, `internal/realtime/view/`, `internal/plugin/` (`enrichment.go`, `watch.go`, `objectstream.go`, `schemas/host_api.v1.json`, `sdk/go/sdk.go`, `sdk/js/src/types.ts` for `partial`) | 1 | 2 |
| 4 | **Plans, settings, Session, export.** `LoadPlans` over descriptors and config with `OnChange`; descriptor `loadPlan` and validation; the Secrets plan and the Events opt-out; config fields, per-cluster resolution, the global setter RPC; Session: `LoadDetails`, new status and object fields, feature flag, "details done after rows". | `internal/realtime/engine/`, `internal/resource/descriptor.go`, `internal/resource/builtin.go`, `internal/config/`, `proto/klados/v1/config.proto`, `internal/server/` (config handler, `realtime.go` wiring, `download.go` export), `internal/realtime/session/` | 1 | 2 |
| 5 | **Frontend.** Details progress in `ViewStore` and the status chip, "Load details" button, shimmer and on-demand placeholders for pending cells, sort marker kept while the sort waits for details, metadata fidelity in `ObjectStore`, `ViewObjects` and the plugin object stream, settings controls (global and per cluster), frontend debug totals. Contract server extended to script details. | `frontend/src/lib/realtime/`, `frontend/src/routes/settings/GeneralSettings.svelte`, `ClusterSettings.svelte`, `frontend/bindings/…/config` facade, `internal/realtime/transport/contractserver/` | 1 | 3 |
| 6 | **Fake cluster, load test, browser checks.** Everything under "The fake cluster" in 22.14, the `--fake-cluster` keys, the load-test profiles, the `plans` browser group. | `internal/realtime/synthetic/`, `cmd/fakecluster.go`, `internal/realtime/loadtest/`, `mise.toml` (task), `e2e/browser.mjs` | 1 (2 for its integration runs) | 3 |
| 7 | **Integration pass** (as built: 22.20; it also touched `engine.go` for an `AutoLimit` test knob, `internal/realtime/synthetic` and `cmd/fakecluster.go` for `fail_full`, and `e2e/browser.mjs`). The new suites on the real pairs in `internal/realtime/engine`; engine integration tests through the real reflector over the fake cluster (Secrets without payloads, metadata first end to end, on demand, settings changes reaching a started Store as an Upgrade, a restart after a change of steps, a relist during the full sweep); measurements on the fake cluster recorded here as "as built"; `docs/PLUGIN_ARCHITECTURE.md` for `loadPlan`, `partial`, and that a Store restart delivers DELETED, then ADDED, for objects that still exist (22.12 decision 19). | `internal/realtime/engine/*_test.go`, docs | 2 to 6 | 4 (alone) |

**What task 1 built** (`audit/wave-10` plus the task 1 commits): every type, signature and proto field of 22.12, generated; the normative helpers as code (`ValidatePlan`, `SelectorFills`, `PartialFor`, `CombineSteps`, `StepDone`, `CompareResourceVersions`, `DetailsProgress`, `Settles`, `Visible`), unit-tested in `internal/realtime/plan_test.go`; reference implementations in `internal/realtime/realtimetest` (`RefStores` with steps, entries, `Visible`, tombstones, names across steps, retirement with kept entries, restarts on plan changes, the 400 fallback and the resourceVersion guard, `Upgrade`, auto, details with their state, and rows-only, in `refstore.go`; the scripted `Projector` honouring `Partial`; `RefViews` with `Settles`, the `Provisional` rule, CEL-details status and demand; `Sources` keyed by step with `StepRef`, `LatestStep`, `StartedStep`; scripted `Plans` with `SecretsPlan` and `MetadataFirstPlan`); four opt-in suites, passing on the references; mechanical updates elsewhere with no behaviour change (`Project(…, nil)`, `Sink.Delete(uid, "")`, factories taking and ignoring the default step, no-op `Store.Upgrade` and `View.Upgrade` in the real Stores and Views, `ObjectEvent.Fidelity` carried through the plugin object stream).

**The suites, and the wrong implementations they catch.** Each mutant below was applied to the reference implementations, run against the four load-plan suites, and failed them (the review's own mutants, M-numbers from `docs/audit/review-loadplan-contract.md`, are included; its M4, M5, M6 and M21 tested re-planning rules that no longer exist, and M8 tested the unparsable-names rule the resourceVersion guard replaced):

| Wrong implementation | Caught by |
|---|---|
| a step's EndReplace deleting every step's entries | stores: "steps start per plan", "a step's snapshot reconciles only that step's objects" |
| Delete removing every step's entry | stores: "under a first sweep each sweep's snapshot and deletes keep to its entries" |
| the unchanged-RV shortcut checking the visible Record (an upgrade skipped) | stores: same case, "a full object with the resourceVersion of a metadata Record upgrades it" |
| the newest entry winning regardless of fidelity (downgrade) | stores: "a full object with the resourceVersion …" |
| M1: the first sweep before a step at equal fidelity | stores: "a step beats the first sweep at equal fidelity" |
| no tombstones; a tombstone hiding equal versions; tombstones dropped once no entry remains (a delete lost between sweeps) | stores: "a delete hides older entries …", "an object moving between steps … in every order", "a delete between the sweeps is not lost" |
| M26: the losing UID of a name without a tombstone; the incoming UID always winning a name | stores: "across steps the newer of two UIDs with one name stays" |
| no Version re-stamp | stores: "under a first sweep …" |
| full steps starting with the first sweep; a refused first sweep starting the steps | stores: "the full steps start once the first sweep is done; then it retires", "a first sweep that cannot load starts no step" |
| retirement never happening, dropping every first-only entry, keeping every first-only entry | stores: "… then it retires", "a delete between the sweeps …", "status follows the first sweep …" |
| M7: deletes not advancing the watermark | stores: "… then it retires" (h is dropped by a delete well before `RetireTimeout`) |
| demand ignored | stores: "on demand …", "auto …"; views: "on demand, a detail sort demands …" |
| M2: a synchronous `Upgrade` | stores: "Upgrade from inside a callback of the Store" |
| plan changes ignored; every plan change restarting the Store | stores: "settings changes reach a started Store only as an Upgrade", "a change of a started Store's steps restarts it" |
| no 400 fallback | stores: "a step refused with 400 restarts …"; views: "a refused step still lets the View settle" |
| no resourceVersion guard (the review's S1) | stores: "an unparsable resourceVersion with several steps restarts by the default plan" |
| no `Details.State` | stores: "a failing full step shows in Details …"; views: "a failing full sweep reaches the View's details" |
| a status published before its changes | stores: "status follows the first sweep, details … never ahead of changes" |
| plans applied to keyed Stores | stores: "Stores keyed with a field selector ignore plans"; objects |
| settling at `LoadComplete`; B1, settling under on demand | views: "a sort on a detail column waits …", "on demand, a detail sort waits in arrival order for the details it demands" |
| M23: non-matching Records holding the sort back | views: "only matching Records hold the sort back" |
| M10: later Coverage bindings not upgraded | views: "after demand, Stores a later Coverage binds are upgraded too" |
| no demand from a sort or CEL filter; `Provisional` from the order alone; a CEL filter waiting for details reported LIVE | views: "a CEL filter on a detail column …", "a sort on a detail column …" |
| a pending cell returned as null; `Partial` ignored; plugin columns computed; M11, a constant answering `C` but not `sort:C` | partial: each of its cases (and the stores cases that read cells) |
| a metadata Record counted as full | objects |

**Starting points (after task 1 and its review fixes, `docs/audit/review-loadplan-contract.md`).** Every new Go test package needs a `TestMain` calling `testenv.Main`. Run suites with a short `-timeout` and `-race`; the plan suites take a few seconds each (the retirement case waits about 3 s for `RetireTimeout`).

- **Task 2, Stores and Sources.** Owns `internal/realtime/store/`, `internal/realtime/source/`. Implements `realtime.Store` with steps (the package comment of `api.go`, "Load plans", is the specification; `realtimetest/refstore.go` is a slow, simple reading of it), `Store.Upgrade` (a no-op stub today in `store.go`; asynchronous, callable from inside the Store's own callbacks), per-step `Sink`s, `Sink.Delete(uid, rv)` and the reflector's 400 as `StateInvalidQuery`. Reads `store.Config.Plans`, `RetireTimeout`, `AutoLimit` (fields exist, unread); add a rows-only start option for the suite's `StoresDeps.RowsOnly`. In `sink.go` one `sink` per step (`seen`, `open`, the shortcut per step, EndReplace walking the step's entries); in `store.go` entries per UID per step, `install`/`remove` through `realtime.Visible`, tombstones and watermarks, retirement of First as a committer barrier once `realtime.StepDone` holds for every step, the Version re-stamp, `startSourceLocked` per step from `cfg.Sources(key, step)` with `step=` on the ctx logger, the steps started only once First has loaded; status by `realtime.CombineSteps` or First's, Details (with `State`/`Message` of failing full steps) at commit. Plan changes: subscribe to `Plans.OnChange`, restart on different `Steps`, self-upgrade when the new plan has no First or says always; restart by `DefaultPlan` on a refused step and on an unparsable resourceVersion in a Store with several steps (a restart drops every entry and tombstone in one commit, then begins again SYNCING; only the demand survives). In `source/`: `NewFactory` passes `step` to the reflector (today it ignores it), `RESTAPI` ANDs the selector, sends the metadata Accept headers, rewrites `apiVersion`/`kind`, fills `SelectorFills` fields, cuts full responses down (`partial=false`), and the reflector passes the watch event's RV to `Delete` (`""` for `DeletedFinalStateUnknown`). Wire `RunLoadPlanStoresConformance` and `RunLoadPlanObjectsConformanceWithStores` into `store/conformance_test.go` with a constructor that maps every `StoresDeps` field; keep every existing suite and `TestFirstLoadIsCommittedInArrivalOrder` green. Budget: entries of both fidelities count; rows-only runs full steps and keeps no bytes. Debug lines of 22.13 (`rt.store.plan`, `rt.store.retire`, `rt.store.upgrade` without a reason, details on `rt.store.status`).
- **Task 3, Projection, Views, plugin enrichment.** Owns `internal/realtime/projection/`, `internal/realtime/view/`, `internal/plugin/` (`enrichment.go`, `watch.go`, `objectstream.go`), and for the plugin `partial` flag `schemas/host_api.v1.json` (`WatchEvent`), `sdk/go/sdk.go` (`WatchEvent`) and `sdk/js/src/types.ts`; the schema and `types.ts` are maintained by hand (`mise run generate:plugin-types` generates neither). `types.ts` is the UI plugin context's `ctx.k8s.watch` event: task 3 fixes the field name `partial` there, task 5 fills it. Implements `Projector.Project`/`ProjectWithStats` with `partial` (today ignored; `projector.go`): keep `freeVariables`' identifier set and a plain path's first segment on the evaluator in `compile.go`, apply the three-step rule of `Project`'s comment in `project`'s per-id loop. Add a `PartialHarness` for the real Projector in `projection/conformance_test.go` (`Metadata`: `Name`, `Namespace`, `Age`-like ids of the pods descriptor; `Detail`: ids such as `Ready`/`Status`, with `Detail[0]` a column that has a `sortExpr` of its own, since the suite now requires `sort:<Detail[0]>` to be a real id; `Filled`: a user column such as `{Name: "T", Expr: "type"}` with `FilledField` "type"; `BoundCEL`: `metadata.labels.exists(spec, spec == "app")`) and run `RunPartialProjectorConformance`. Views: in `view/views.go` the settle check becomes `realtime.Settles` with a counter of matching `MetadataOnly` Records whose sort cell is pending (next to `sortPending`, told apart by `MetadataOnly`); `Settles` now holds the sort while any Store has `Details.Pending > 0`, on demand included; `Provisional` true while that counter is non-zero and unsettled; CEL cells pending for details give `SYNCING` with details in the message (not "computing N rows"); `Status.Details` from `realtime.DetailsProgress` (it carries `State`/`Message`); demand and `member.Upgrade` (a no-op stub in `member.go` today) by the `View` comment, logging `rt.view.upgrade reason=…`; run `RunLoadPlanViewsConformance` in `view/conformance_test.go`. Plugins: skip queueing `MetadataOnly` Records in `enrichment.go` (they are enqueued as usual when the full Record commits); `partial: true` on Wasm watch event envelopes for `Fidelity() == FidelityMetadata`, in the schema and both SDK type files; `objectstream.go` already carries `Fidelity`. `MergeDescriptor` needs no change: it already keeps the built-in descriptor's fields, `LoadPlan` included, and replaces only the columns.
- **Task 4, Plans, settings, Session, export.** Owns `internal/realtime/engine/`, `internal/resource/descriptor.go`, `internal/resource/builtin.go`, `internal/config/`, `proto/klados/v1/config.proto`, `internal/server/` (config handler, `realtime.go` wiring, `download.go` export), `internal/realtime/session/`. Implements `realtime.LoadPlans` over descriptors (`Descriptor.LoadPlan`, `IsVirtual` gives `DefaultPlan`; convert `LoadStepSpec` with `realtime.ValidatePlan` at load, logging once; integral numbers become `IntCell`) and settings (`config.LoadingConfig`, per cluster over global, `FullSweep` strings to `realtime.FullSweep`, unknown strings unset, no First when the descriptor says `resource.LoadPlanNever` or the plan has no full step). `OnChange` is fed from the `config:updated` and `plugins:loaded` subscriptions in `internal/server/realtime.go` (around line 89); add `engine.Config.Plans` (it does not exist yet) and pass it to `store.Config.Plans`. The Secrets plan is `realtimetest.SecretsPlan(false, …)` as a descriptor; Events opt out. The global setter RPC and per-cluster fields: `RealtimeSettings` deep-copies the global pair and `ClusterPrefs.Clone` the per-cluster one. Export (`download.go`, `settle` and `writeExport`): call `view.Upgrade()`, wait until `Status().Details.Pending == 0` as well as for the state to leave syncing, and count `MetadataOnly` Records in the summary like rows-only ones (written as their metadata object). Session: `ViewStatus.details_*` (pending, loaded, on demand, state, message) from `View.Status().Details` with the once-a-second limit, the end of details (`details_pending` reaching 0) sent like LIVE after a WindowState computed after it, `LoadDetails` calling `View.Upgrade` (log the reason), `Welcome.features` "load_details", `FetchedObject.fidelity`, `ObjectEvent.fidelity` (from `realtime.ObjectEvent.Fidelity`) and `ObjectState.fidelity` metadata.
- **Task 5, Frontend.** Owns `frontend/src/lib/realtime/`, `GeneralSettings.svelte`, `ClusterSettings.svelte`, the config facade, `internal/realtime/transport/contractserver/`. Reads the proto fields of 22.12 behind `features.includes("load_details")`; an older server sends none. Pending cells with `details_on_demand` render as "not loaded", without it as shimmer; `details_state`/`details_message` explain details that do not arrive; `provisional_order` keeps the "in load order" marker while the sort waits for details. The UI plugin context's `ctx.k8s.watch` fills `partial` (the field task 3 adds to `sdk/js/src/types.ts`) from `ObjectEvent.fidelity`, in `frontend/src/lib/plugins/object-stream.ts` (task 5 owns it for this). `ClusterSettings.svelte` `save()` builds a new `ClusterPrefs` and `SetClusterPrefs` replaces the whole entry: it must send `realtime`, and must stop dropping `savedFilters` and `columnPrefs` (an existing bug: saving cluster settings wipes them). The contract server builds real Stores from `realtimetest.Sources` (keyed by step) and can set `realtimetest.Plans` to script details.
- **Task 6, Fake cluster, load test, browser checks.** Owns `internal/realtime/synthetic/`, `cmd/fakecluster.go`, `internal/realtime/loadtest/`, `mise.toml`, `e2e/browser.mjs`. Everything under "The fake cluster" in 22.14; no Go contract of task 1 changes for it. Its integration runs need task 2's metadata requests.

### 22.19 Concurrent work on object watches

An agent is changing how single-object watches are served. When this section was finished `audit/wave-9` was still at `f3c191e` (the baseline above, where `Objects.Watch` reuses a warm Store found by `Lookup`, which requires `LIVE`, and rows-only Records reach the client with `object_unavailable`), but that agent's branch `worktree-agent-a454c6ac0a2cfae47` had two commits on top of it, read for this section:

- `592a846` "serve object watches from the covering Store while it loads": `Objects.Watch(ctx, ref, need Fidelity, cellIDs)`; the covering Store (cluster-wide, else namespace, found with the new `Stores.AcquireExisting`) is used in any state but FORBIDDEN and TOO_LARGE as soon as it holds a Record of the object at the needed fidelity; a dedicated single-object Store (`realtime.SingleObjectKey`) is held only while it can tell more, including "(c) the covering Store holds the object below need (rows-only, a metadata-only Store)"; `Current` picks the higher fidelity, then the newer resourceVersion. It adds `realtime.Fidelity` (`FidelityNone`, `FidelityMetadata`, `FidelityFull`; its comment says "a later step; no Store builds them yet"), `Record.Fidelity()`, `realtime.Redacted(gvr)`, and `ObjectState.fidelity` (11, enum `ObjectFidelity`) and `redacted_fields` (12).
- `eaa8cb2` "stop a single-object Store when its last watch goes": single-object Stores have no grace period.

What changed in this design because of it: the `Fidelity` type, its ordering and `ObjectState.fidelity` are taken from that branch instead of the `Fidelity` and `object_partial` drafted first (22.12); metadata Records are marked with `Record.MetadataOnly` so `Record.Fidelity()` can report them; `FetchedObject` and `ObjectEvent` reuse the `ObjectFidelity` enum. Its serving rules need no change for metadata Records. Two things to check when both have merged: (1) `Lookup` still means "LIVE" and, under a first sweep, LIVE means the rows are complete with details possibly pending, which that branch's "covering Store in any state" rule does not depend on; (2) both touch `internal/plugin/enrichment.go`, `internal/realtime/realtimetest/` and the proto, so task 1 is written on top of that branch once it has merged, or copies its types verbatim if it has not (22.12).

### 22.20 As built: the integration pass (task 7)

**The suites on the real pairs** (`internal/realtime/engine/plans_conformance_test.go`): the load-plan Stores suite on real Stores with the cel-go Projector (each column id of the suite's scripted Projector becomes a descriptor column whose expression is the id, so the suite's column changes reach it), the load-plan Views suite on real Views over real Stores, the load-plan Objects suite on real Objects over real Stores. All pass, also under `-race -count=10`.

**End to end** (`internal/realtime/engine/loadplans_*_test.go`): the real reflector over the fake cluster's **HTTP** API (`synthetic.HTTPConnector`), the app's `engine.Plans` over the built-in descriptors, the real Session, behind a test HTTP gate that holds or fails the pod lists of one fidelity. The in-process `synthetic.Connector` never makes a metadata request (it serves full objects, which the Source cuts down, as for `partial=false`), so payload and metadata figures need the HTTP path.

| Scenario | Test |
|---|---|
| Secrets: no Helm payload byte served, Type `helm.sh/release.v1` and Keys 1 on Helm rows, the drawer gets the whole Secret (one payload) | `TestSecretsLoadWithoutHelmPayloads` |
| Metadata first on pods: rows LIVE and sorted with details pending, cells pending, then filled; `details_pending` never rises after it ended; first sweep retired; one list of each fidelity | `TestMetadataFirstPodsEndToEnd` |
| On demand: Load details, a sort by a detail column, a CEL filter on a detail column, an export each start the full sweep once; the drawer does not | `TestOnDemandStartsTheFullSweepOnlyOnDemand` |
| Settings change on a warm Store: an upgrade, no delete, no second metadata list | `TestSettingsChangeUpgradesAWarmStore` |
| Descriptor step change: a restart, one delete per row for listeners, rows back by the new plan | `TestDescriptorStepChangeRestartsAWarmStore` |
| 410 of the metadata sweep during the full sweep, with a delete no watch saw and a create | `TestRelistOfOneStepDuringTheFullSweep` |
| `partial=false` | `TestMetadataSweepOfAServerThatIgnoresMetadataRequests` |
| A failing full step as `details_state` ERROR with a message, cleared on recovery | `TestFailingFullStepReachesTheClientAsDetailsTrouble` |
| `auto` at and above its limit | `TestAutoFullSweepOnBothSidesOfItsLimit` (`engine.Config.AutoLimit`, a test knob) |
| Seams: details end never ahead of their rows; reconnect while details load; settings and a step change during the metadata sweep; export (final metadata Secrets do not hold it, the full sweep does); the drawer while its covering Store restarts or upgrades; FetchObjects and plugin object streams on metadata Records; a cluster-wide 403 falling back to namespace Stores under metadata first; a deferred detail sort moving rows once, before the details end; two sweeps against the budget | `loadplans_seams_test.go`, `loadplans_restart_test.go`, `loadplans_consumers_test.go`, `loadplans_rbac_test.go`, `loadplans_sort_test.go`, `loadplans_budget_test.go` |

**Browser checks** (`e2e/browser.mjs`, group `plans`, 14 checks): shimmer on pending cells filling in; `rt.fe.view.details` once, `details_disturbed` 0, `resorts` at most 1; the hovered row staying put while details fill and when a deferred Status sort applies; under on demand the chip, not-loaded cells, no full list until "Load details" (one `rt.store.upgrade`), the drawer not starting it, a Status sort starting it; the trouble chip against `fail_full=pods` (a new fake-cluster key: full lists and watches of that resource fail with 500, metadata and single-object requests work); a per-cluster override set in the cluster settings page taking effect while that cluster's saved filters and column prefs survive the save. Cells under the trouble chip render as not loaded, not as shimmer, since nothing is loading. Measured there (1,500 pods, `ttfb_ms=2000`, `bytes_per_s=50000`): rows LIVE after 4.1 s, details complete after 17.5 s; deferred sort, Load details and on-demand sort each about 13.4 s of full sweep; `details_disturbed` 0 and `resorts` 1 in every run.

**No fault found across the seams.** Every scenario above passed against the code as merged; the only code changes of this task are the `AutoLimit` knob and `fail_full`. (A first version of the restart test demanded `exists` true throughout; one loaded `mise run ci` run showed the loading gap described under decision 19, so the test now checks what `ObjectStore` would show.) Two behaviours the owner may want to decide on:

1. **A Store that goes rows-only during the two sweeps' overlap stays rows-only after retirement.** With a budget the single sweep fits (2.06 MB for 300 pods, budget 2.57 MB) the overlap passes it, the Store drops its objects (rows-only, as 22.4 intends), and after retirement it holds 0.5 MB but does not get its objects back: `restoreRowsOnly` wants free budget of 1.5 times the object bytes dropped, measured at the overlap's peak, and runs only on budget events. Rows, cells and details are all correct; the drawer fetches and export skips objects, as for any rows-only Store. Re-estimating the dropped size at retirement would fix it, at the price of a second estimate that could make a Store flap. Covered as is by `TestBudgetWithTwoSweepsOverlapping`. **Fixed after the final review (S1, second round):** a step's entry that no tombstone hides removes the first sweep's entry of the UID, and the first sweep keeps no entry of a UID a step shows, so the overlap never holds more than the steady state and a Store whose steady state fits never goes rows-only for it, at any margin (`store.TestTheOverlapOfTwoSweepsDoesNotLeaveAStoreRowsOnly`, three margins). The first round's version (dropping only the replaced entries' bytes under pressure) left their Record overhead and scanned every first-sweep entry on each budget check; it is gone. `droppedSize` leaves the first sweep's bytes out and retirement kicks the budget, for a Store that goes rows-only for other reasons (`TestRetirementKicksTheBudget`).
2. **Export now waits for the full sweep under the same 30 s timeout** (`ViewExport.Timeout`) that covered syncing only. At 100k pods on a slow link (22.2: 22 to 40 s of full sweep) an export started right after opening the list can fail with "view did not finish loading details".

**Measured** (12-core Ryzen 7600X, every Go run with `GOMAXPROCS=6`; the owner was using the machine, 1-minute load average 1.3 to 3.6 during the benchmarks and 1.9 to 2.4 during the load tests; load tests over HTTP in process, the fake API server rendering in the same process; baseline `e4b45b0` in a second worktree, same flags):

| Figure | Design | Measured | Gap |
|---|---|---|---|
| Metadata sweep wire bytes, pods (100k, gzip) | 25 to 35 % of the full list (22.2) | 13.5 MB, 30 % of 44.7 MB | within |
| Rows LIVE, metadata first against one full sweep (loopback, not bandwidth-bound) | about 2.4 times sooner from decode CPU (22.2) | 2.24 s against 4.68 s, 2.1 times; after the second review round 2.15 and 2.17 s against 4.74 and 4.61 s, 2.2 times | 0.2 times short |
| Details complete with metadata first | full sweep after the metadata one | 6.96 s (single sweep 4.68 s); after the second review round 6.73 and 6.79 s (single sweep 4.74 and 4.61 s) | +2.1 s, as designed |
| Extra memory while both sweeps hold the objects, 100k pods | 100 to 200 MB (22.4) | peak heap 1,788 MB against 1,424 MB, +364 MB; after the second review round (a step's entry replaces the first sweep's) 1,496 and 1,454 MB against 1,398 and 1,387 MB, +98 and +67 MB | within (was 1.8 to 3.6 times the estimate) |
| Heap per object after retirement | at most +20 % against one sweep (22.14) | 7,586 B against 7,137 B, +6.3 %; after the second review round 7,539 and 7,536 B, +5.6 % (whole load-test heap; the Store alone is +24 B, see the correction below the table) | within |
| First-sweep entries surviving retirement | 0 | 0 dropped, 0 kept, 0 expired; 0 of 100,000 Records not full | within |
| Secrets list wire bytes (10k Helm at 50 KB, 2k others) | at most 2 % of the full list (22.14); 50 to 75 times less (22.10) | 4.62 MB against 375.6 MB: 1.23 %, 81 times less; 0 payload bytes | within |
| Secrets list LIVE | well under a second after the first byte (22.10) | 0.11 s | within |
| Heap per object, 100k pods, `TestLoad` | no regression | 7,136 B, baseline 7,136 B | none |
| CPU per change, steady churn at 1,076/s | no regression (design about 140 µs) | 270 µs, baseline 269 µs | none against baseline; 1.9 times the design, as before |
| Cold sync to LIVE, 100k pods | no regression | 4.15 s, baseline 4.22 s | none |
| Change to window p99 | under 200 ms | 51.6 ms, baseline 65.7 ms | within |
| View benchmarks (index build, reposition, window, filter change, facets; 6 runs) | no regression | geomean −1.8 % against baseline; allocations identical; IndexBuild 100k −5 to −8 %, Facets maintained 100k +1.2 % (p=0.004), the rest not significant | none |
| Projection, full pod | no regression | 7.08 µs cells / 14.2 µs with enrichers, baseline 7.13 / 14.1 µs; allocations identical | none |
| Projection, metadata pod | — | 4.0 µs, 73 allocations (full: 7.1 µs, 123) | — |
| Store ingest, 100k pods (one run) | no regression | heap 5,809 B per object, identical to baseline; 97k objects/s against 84k (one sample, load-dependent) | none |

**Correction (after the final review's N5).** The +449 B per object after retirement above is the whole load-test heap (Views, the Session and the fake API server included, garbage possibly too), not the Store's, and "one more map entry per object" did not explain it. Measured on the Store alone (`store.BenchmarkIngest100kMetadataFirst` against `BenchmarkIngest100k/pod`, 100k pods, `GOMAXPROCS=6`, heap after two GCs): 5,869 B per object after retirement against 5,810 B for one sweep, +59 B; the heap profile puts it in the full step's `entries` map (`putEntry`, 4.6 MB) and the visible index's growth during the overlap. A Store whose plan is left with one step and no tombstone after retirement now returns to single mode (`store.TestAOneStepPlanReturnsToSingleModeAfterRetirement`): 5,834 B per object, +24 B (the visible index sized for the overlap). Plans that keep several steps (Secrets) keep the per-step index, about 50 B per object, which the budget does not count.

## 23. Sorting by what is not in the objects: CPU and memory

The owner, after an hour with the native client: "You should be able to sort by CPU and RAM in
list." The order has to be right for the whole list, so the pod that uses most is on top
wherever it was.

### 23.1 What was there, and why it does not do

- **Derived cells and enrichers** compute from the object, at ingest.
- **Plugin outputs** come later than the object, and go into its Record: the Store commits the
  object again (`Reproject`). For the use of pods every round would be a commit of every pod,
  told to every View, window and object watch of the cluster, whoever sorts by what.

So the values stay outside of the Records, and only the View that is sorted by them has them.

### 23.2 The parts

- `realtime.Outside` says which columns it has (`Has`), and reads one for all objects of a
  scope at once (`Read`). The answer, a `Reading`, is numbers by column, namespace and name;
  it never changes. `services.MetricsService.Usage` is the one there is: `use:cpu` and
  `use:memory` of pods and nodes.
- **A family of Views** (`view/outside.go`) whose sort is such a column takes its sort keys
  from the last Reading. Asking for it is a goroutine of its own; an answer is a rebuild of
  the family's orders, off the lock as after any burst. Between two answers the order is kept
  as always, in O(log n) for an object that comes, goes or changes. Views with another sort
  are other families and notice nothing.
- **Order**: by the value; equal ones, and those without a value, by namespace and name (not
  by UID, as elsewhere: most pods of a cluster are equal, and a list by UID looks random).
  Those without a value are last in both directions. Values are rounded to 1m of a CPU and 1
  MiB, so pods that do nothing do not change places.
- **The first answer** is waited for as a detail sort waits for details (22.7): arrival order,
  `Provisional`, then the order once. The native client keeps the rows of the sort before
  until then, so they move once. An error ends the wait, too: the rows are by name then, and
  `WindowResult.Trouble` says why. A later error keeps the last Reading, and says so as well.
- **What the cells say** has to be what the rows are sorted by, or 90m stands above 120m:
  `WindowResult.Reading` goes with the window, and the native client takes the number from it.
  The line beside it is still that of the last minutes.
- The CEL filter, facets and sums do not know these columns. An export of the native client
  has the order, as it uses the same View.

### 23.3 Who is asked, and how often

One question for a scope, for all who are sorted by it: any window, upwards or downwards, and
from metrics-server CPU and memory in one, also for the cells of an unsorted list. It is asked

- only while somebody holds the View, and a question under way ends with the last who does;
- only once the last answer was looked at (`Window`): a list behind another page, in a
  minimized window of the native client, or in a browser that takes no more, asks nothing,
  however long it is open;
- not before the list has loaded, so that its size is known (23.4), and it is known what the
  cluster has metrics from;
- every 15 s, or at the pace of metrics-server (the window of its answer, up to a minute), or
  20 times as long as the answer took, whichever is longest: a source that is slow is asked
  less often, never more than a twentieth of the time.

metrics-server is asked for the namespaces that are selected, one request each, or for all.
Prometheus gets one instant query for the column, `sum by (namespace, pod)` as in the charts;
if it knows nothing of it, metrics-server is asked. Nodes that node-exporter names by address
are found with a list of the nodes, which was read with every question before. Now it is kept
for five minutes, or one if an address is new.

### 23.4 What a round costs, and the limit

Measured on 27 December 2026 with `GOMAXPROCS=2` (Ryzen 5 7600X, load average 6):

| Pods | metrics-server's list, two containers and three labels each | decoding | Prometheus' own engine, CPU, three series a pod | the new order, with one filter |
|---|---|---|---|---|
| 10,000 | 4.2 MB JSON, 2.8 MB protobuf (0.2 MB gzip) | 79 ms, 21 ms | 70 ms, 55 MB allocated, 1 MB of answer | 6 ms |
| 20,000 | 8.4 MB, 5.6 MB (0.4) | 154 ms, 44 ms | (between them) | 24 ms |
| 100,000 | 42 MB, 28 MB (2.2) | 799 ms, 203 ms, 440 MB allocated | 0.8 s, 550 MB allocated, 10 MB of answer | 135 ms, 20 MB allocated |

klados asks for protobuf. The whole round of 20,000 pods with the fake metrics-server is 90
ms, of which 3.6 MB are kept. In the native client the order is on screen 0.1 s after the
click if the answer was there for the cells already. The order alone would do for 100,000;
what is asked of the cluster would not: half a gigabyte of garbage in Prometheus four times a
minute is what ends a small one. So the limit is **20,000 objects** (`metrics.MostUsed`):
above it nothing is asked, the list is by name, and says that fewer namespaces have to be
selected. The same limit holds for the cells of the rows on screen where metrics-server is the
only source (it was 200).

Not tried: a real metrics-server and a real Prometheus.

### 23.5 In the list

- The order changes only with an answer, and not under the hands of the user: for two seconds
  after the pointer moved over the rows, or a key was used, the list stays as it is.
- At its top the list stays at the top, whatever is selected: who sorts by use looks at the
  first ones. Further down the row under the pointer, the selected one or the first one holds
  its place, as in every list.
- The first click on such a column sorts downwards.

### 23.6 The web app

Its Views have the sort already: `sort.column_id` is `use:cpu` or `use:memory`, with
`provisional_order` until the first answer. Its list lacks the rest, which was left: the two
columns are no columns of the list but an addition of the page (`sparklineColumns`), with
values of `GetListMetrics` for 200 rows at most. It takes: the cells of the Reading in
`toCells`, and rows sent again when only the Reading changed (`session/views.go`, about 30
lines); `Trouble` in `ViewStatus` or `WindowState` (proto); the columns in the column settings
of the list instead of the menu's switches, with title, arrow, number and line; and the
stillness of 23.5.
