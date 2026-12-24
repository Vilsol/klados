# Pod Containers Column

> **Status: a design of 2026-08-01, kept as a record.** Built: `internal/resource/enrichers/pod_containers.go`, `CellContainers.svelte`.

Date: 2026-08-01
Revised: 2026-08-01, after review by four independent reviewers (Kubernetes
semantics, codebase integration, CSS/rendering, adversarial UX).

## Problem

The pod list summarises container health as `Ready 2/3` plus a `Status` badge.
That tells you something is wrong but not which container, not why, and not
whether the trouble is current or historical. Init container failures are worst
served: `Status` shows `Init:0/2`, which names neither the container nor the
reason.

Lens solves this with a row of small coloured squares, one per container. Its
encoding has two gaps we want to close:

- Nothing distinguishes "scheduled, image pulling" from "running, not yet
  passing readiness". Both read as pending.
- A crashlooping container renders the same as a cleanly finished one, because
  `CrashLoopBackOff` lives in `state.waiting` alongside `ContainerCreating`.

## Goals

- One square per container, all three container groups, at a glance.
- Distinguish actively-broken from already-failed from never-started.
- Deterministic container order regardless of state.
- Discoverable without a legend: hover any square for name, state and timing.
- Click a square to open that container's logs.

## Non-goals

- Eviction and other pod-level conditions beyond Terminating and NodeLost.
- Changing the existing `Ready` or `Status` columns.
- Sorting by health or severity. The column sorts by container count only.
- Styled tooltips. Native `title` for v1 (see Tooltips).
- Deep-linking to a container's logs by URL.

## State model

Eight states. Three pod-level rules run first and apply to the whole row; the
per-container rules then run in order, first match wins.

### Pod-level

| Rule | Effect | Condition |
|---|---|---|
| P1 | all squares `unscheduled` | `spec.nodeName == ""` |
| P2 | all squares `unscheduled` | `status.reason == "NodeLost"` |
| P3 | `terminating` modifier | `metadata.deletionTimestamp` set && phase ∉ {`Succeeded`, `Failed`} |

P1 keys on `spec.nodeName`, **not** the `PodScheduled` condition. Pods bound
directly — static pods before their first status, custom binders, scheduler
extenders — can carry live `containerStatuses` with no `PodScheduled` condition
yet, and keying on the condition would grey them out wrongly. Squares are still
drawn, one per entry in the `spec` arrays, so the row shows how many containers
to expect.

P2 covers an unreachable node. The node lifecycle controller sets
`status.reason = "NodeLost"`, and container statuses then freeze at their last
reported values — typically `running`/`ready`. Without this rule a pod on a dead
node renders entirely green. It reuses the `unscheduled` treatment because it
means the same thing operationally: no kubelet is reporting, so we do not know
what is running. Only the tooltip differs.

P3 is a modifier, not a state: states derive normally and the whole strip renders
at 60% opacity. During graceful shutdown the containers really are still running
(up to `terminationGracePeriodSeconds`), so claiming otherwise would be wrong;
the dimming exists for the pod wedged on a finalizer or a stuck volume detach,
where a fully green row is actively misleading.

### Per-container

| Rule | State | Condition |
|---|---|---|
| 1 | `creating` | no status entry exists for this container yet |
| 2 | `completed` | restartable-init && pod is shutting down && `state.terminated` |
| 3 | `creating` | `state.terminated` && not settled |
| 4 | `completed` | `state.terminated` && `exitCode == 0` |
| 5 | `failed` | `state.terminated` && `exitCode != 0` |
| 6 | `healthy` | `state.running` && `ready == true` && `started !== false` |
| 7 | `starting` | `state.running` |
| 8 | `crashloop` | `state.waiting` && `reason == "CrashLoopBackOff"` |
| 9 | `creating` | `state.waiting` && `reason` ∈ {`ContainerCreating`, `PodInitializing`, ``} |
| 10 | `blocked` | `state.waiting`, any other reason |
| 11 | `unscheduled` | no state field set at all |

Two predicates:

- **shutting down** — pod phase ∈ {`Succeeded`, `Failed`} or
  `metadata.deletionTimestamp` is set.
- **settled** — pod phase ∈ {`Succeeded`, `Failed`}, or the container is
  **run-once**, or `spec.restartPolicy == "Never"`, or
  (`spec.restartPolicy == "OnFailure"` && `exitCode == 0`).
- **run-once** — an ephemeral container, or an init container whose own
  `restartPolicy` is not `Always`.

**Rule 6 needs `started`, not just `ready`.** With a `startupProbe` and no
`readinessProbe`, kubelet computes the two independently: no readiness worker
exists so `ready` is set `true`, while `started` stays `false` until the startup
probe passes. Testing `ready` alone paints a solid green square on a container
the kubelet is still gating. `started` is a `*bool`; treat absent as true for
older kubelets, hence `started !== false` rather than `started === true`.

**Rule 2 stops native sidecars poisoning every completed Job.** Restartable init
containers are SIGTERM'd last during shutdown and terminate with exit 143 (or
137), which rule 5 would render as `failed` — a hollow red square on every
Succeeded Job pod that uses a sidecar. `pod_status.go:32` already guards the
equivalent case when computing the Status column.

**Rule 3 stops flicker under a restarting policy.** An *app* container that exits
0 under `restartPolicy: Always` is not finished — kubelet restarts it, and
CrashLoopBackOff applies to clean exits too, so the square would alternate
hollow-green ↔ red. Between exit and restart it is in transition, which is what
`creating` means.

**Which is why `settled` needs the run-once clause.** The pod's `restartPolicy`
governs restart-after-exit for app containers only. A successful init container
is never re-run by Kubernetes, and ephemeral containers are never restarted at
all. Without the clause, rule 3 swallows every completed init container in an
ordinary `restartPolicy: Always` pod and paints it a permanent amber `creating`
square — which is most service-mesh and migration-init workloads in existence.

**Rule 9 is an allowlist, deliberately, and rule 10 is its catch-all.**
`state.waiting` carries both benign and fatal conditions, discriminated only by a
free-text `reason`. Only three reasons are benign; the failure side is long and
grows with each kubelet release (`ImagePullBackOff`, `ErrImagePull`,
`InvalidImageName`, `CreateContainerError`, `CreateContainerConfigError`,
`RunContainerError`, `StartError`, `ImageInspectError`, `ErrImageNeverPull`, …).
Enumerating the good ones means an unrecognised future reason renders as a
problem. Enumerating the bad ones would mean it renders as healthy. Fail visible.

(`ContainerStatusUnknown` is a *terminated* reason — kubelet writes
`terminated{reason: ContainerStatusUnknown, exitCode: 137}` — so it reaches
rule 5, not rule 10.)

A separate boolean, `restarted`, is true when `restartCount > 0`. It composes
with any of the eight states.

## Visual encoding

Squares are 10×10px with `border-radius: 3px`.

Two orthogonal channels carry the state:

- **Fill** — a live process exists, or is expected to exist right now.
  **Hollow** — it does not.
- **Solid border** — settled, will not change on its own.
  **Dashed border** — still waiting on something external.

| State | Fill | Border | Reads as |
|---|---|---|---|
| `unscheduled` | hollow | dashed grey | no node yet / node lost |
| `creating` | amber | — | pulling image / creating / restarting |
| `starting` | violet | — | up, not ready |
| `healthy` | green | — | up and ready |
| `crashloop` | red | — | thrashing right now |
| `failed` | hollow | solid red | ran, died, done |
| `completed` | hollow | solid green | ran, exited 0 |
| `blocked` | hollow | dashed red | never started, stuck |

The happy path runs grey → amber → violet → green: nothing yet, the platform is
working, your process is up but unproven, proven.

**This started as a hue ramp and that was wrong.** The original grey → amber →
lime → green was meant to read as one axis, the square warming up as the
container comes alive. But a ramp from amber (38°) to green (145°) has its
midpoint near 90° — chartreuse — and any colour on that path is "nearly green" by
construction. At 10px `starting` and `healthy` were not reliably tellable apart,
which defeats the one distinction the column exists to make. No re-shading fixes
it; the premise demands proximity to the destination while legibility demands
distance from it.

The states are now spread far apart in hue instead. Violet is neutral rather than
cautionary, which suits a container that is merely failing readiness during a
rollout, and it stays clear of magenta — magenta sits ~40° from the crashloop red,
making "wait a moment" and "something is on fire" the confusable pair.

Filled red and hollow red are operationally different and worth the distinction:
filled red is thrashing now, hollow red already ended badly or never started.

**The dashed states are drawn as inline SVG, not with `border-style: dashed`.**
Two reviewers predicted CSS dashes would fail at this size and they were right,
though not for the reason given: the problem is not that dashes are too small but
that CSS offers **no control over the dash pattern at all**. Every engine derives
dash length from the border width, at roughly 2–3×, so a stroke thick enough to
read at 10px produces about four long dashes — which stops looking dashed and
collapses `blocked` into `failed`. Thicker and dashier are the same knob, pulling
opposite ways.

SVG separates them. `stroke-dasharray` sets the pattern independently of
`stroke-width`, and renders identically across engines rather than leaving
rounded-rect stroking to each:

```svg
<rect x="0.75" y="0.75" width="8.5" height="8.5" rx="2.25"
      fill="none" stroke="currentColor" stroke-width="1.5" stroke-dasharray="3.0 2.0" />
```

The rounded rect's perimeter is ~30.1 units, so the 5-unit period draws **6
dashes**. Dash length has to clear the stroke width by a wide margin or each
segment comes out about as long as it is thick and reads as a dot — 10 dashes at
`1.7 1.3` against a 1.5 stroke looked like a dotted ring, not a dashed one. At
`3.0` the dash is twice the stroke, which is where it starts reading
as a line again. `stroke="currentColor"` keeps the colour in Tailwind's hands
(`text-muted` / `text-destructive`), so both themes and the configurable palette
still apply.

Only the two dashed states carry an SVG; filled and solid-bordered squares stay
plain CSS. The `<span>` still carries the size, radius and restart ring either
way, so the SVG is additive rather than a second rendering path.

### Restarts

`restarted` renders as a 1.5px amber ring standing 2px clear of the square, via
`outline: 1.5px solid` + `outline-offset: 2px`. Neither property is `border`, so
the ring composes with every row of the table above — filled or hollow, dashed
or solid — without contending for the border channel, which is already carrying
two dimensions here.

**Why `outline` and not `box-shadow`.** The gap has to be transparent so the row
shows through, including its hover and selected backgrounds. Layered box-shadows
cannot do that: shadow layers paint back-to-front with the first on top, so a
`transparent` inner ring simply reveals the amber one behind it, and an opaque
one painted in `--color-bg` punches a visible hole on any row whose background
is not the default. `outline-offset` leaves a genuinely empty gap.

The ring needs headroom or it is clipped: it reaches 3.5px beyond the square
(2px offset + 1.5px stroke), so the flex row carries `h-5` (20px) against a 10px
square, slots are 19px wide with an 18px compression floor, and the row has
`px-2.5` at each end. `h-4` was too short — the ring overran the 3px of vertical
slack and `overflow: hidden`, which exists for the horizontal clip-and-fade,
cropped it. The overflow cannot be limited to one axis: setting the other to
`visible` promotes it to `auto` and makes the strip a scroll container. Two adjacent restarted squares then keep a visible gap
between their rings instead of merging into one smear.

**On the 2px offset.** 1px rendered lopsided — 2px on the top and right edges,
1px on the bottom and left — under fractional display scaling, where the outline
stroke straddles the offset path and each edge rounds to device pixels
independently. The larger offset is both the preferred look and less sensitive to
that rounding, since the error is a smaller fraction of the whole.

An amber ring on an amber `creating` fill merges visually. Accepted: the
combination is rare and the tooltip states the restart count.

### Palette

`theme.css` has no green, amber or violet. Three tokens are added to the `@theme`
block only — the values are identical in light and dark, so unlike the tokens
around them they need no `.dark` or `prefers-color-scheme` override:

```css
--color-state-creating: #f59e0b;  /* amber  */
--color-state-starting: #9575cd;  /* violet */
--color-state-healthy:  #22c55e;  /* green  */
```

Red reuses `--color-destructive` (#ef4444), grey reuses `--color-muted`, and the
restart ring reuses `--color-state-creating`.

**Known divergence:** `badgeClass()` in `ResourceList.svelte:362` renders the
`Running` status badge with `accent`, which is blue (#3b82f6). So a healthy pod
shows green squares beside a blue badge. Green is correct for the squares — it
is what the ramp needs and what every comparable tool uses — and realigning the
badge palette is a separate change to a shared function used by every resource
type. Out of scope here.

## Layout

All three groups, in this order: init, main, ephemeral. Within a group,
**iterate the `spec` array and look up status by container name.**

This is required, not merely prudent. Kubelet's `convertToAPIContainerStatuses`
runs `sort.Sort(kubetypes.SortedContainerStatuses(...))`, which orders main
container statuses **alphabetically by name**, while init statuses go through
`SortStatusesOfInitContainers` (spec order). Iterating `status` would therefore
produce an order guaranteed to differ from the manifest, and one that could shift
as containers come and go.

**Do not reuse `groupContainers()`.** It returns four buckets
(`containers.ts:10-18`), splitting `initContainers` into init and sidecars by
`restartPolicy`. That grouping serves the detail view; here it would break both
the init→main→ephemeral order and the determinism requirement.

Groups are separated by a 1px `border-l` divider, not by a wider gap. Gaps
compress away under pressure (see below) and the boundary would vanish exactly
when the cell is crowded; a border cannot be compressed out of existence.

### Overflow

No cap, no truncation chip, no reordering. Gaps shrink to a floor, then the row
overflows and is clipped.

CSS `gap` is a fixed length and does not respond to flex pressure, so the slack
lives inside a shrinkable wrapper instead:

```html
<span class="flex items-center h-4 px-px overflow-hidden">  <!-- cell, clips -->
  <button style="flex: 0 1 14px; min-width: 13px">          <!-- 14px → 13px, then stops -->
    <span class="block w-2.5 h-2.5 rounded-[3px]" />        <!-- 10px square -->
  </button>
</span>
```

Each wrapper rests at 14px (10px square + 4px slack) and compresses to a 13px
floor. Past that flexbox refuses to shrink further, the row overflows its cell,
and `overflow: hidden` clips it. No JS, no measurement.

The square must be `display: block`. `w-2.5 h-2.5` on a default `inline` span
does nothing — width and height do not apply to non-replaced inline boxes — and
the square would collapse to zero width.

A permanent 8px fade mask sits on the cell's right edge, **with the WebKit prefix
emitted explicitly** — inline styles and Svelte `<style>` blocks bypass Tailwind's
Lightning CSS prefixing, and unprefixed `mask-image` needs WebKitGTK ≥ 2.36:

```css
-webkit-mask-image: linear-gradient(to right, black calc(100% - 8px), transparent);
        mask-image: linear-gradient(to right, black calc(100% - 8px), transparent);
```

When the squares do not reach the edge it is invisible. When they do, the last
one fades rather than being cut mid-square, so "there is more here" stays legible
without a cap or a chip.

**Accepted cost:** with no cap and no count, a container past the right edge is
invisible, and the fade says only *that* something is clipped, never *what*. At
the default 140px width, minus padding and the mask, roughly nine squares fit.
The column is user-resizable if that is not enough.

## Interaction

Clicking a square opens that container's logs in the bottom panel. `BottomPanel`
is mounted globally (`Layout.svelte:41`), so this works from the list without
navigating and without losing scroll position.

```js
bottomPanelStore.addTab({kind: "logs", container: square.name, ctxName, gvr,
                         namespace, name, obj: item, resourceKind, resourceName});
```

`PanelTab` (`stores/bottom-panel.svelte.ts:5`) gains an optional
`container?: string`, forwarded to `LogsPanel` as `initialContainer`. It must
also be added to the `panel:init` payload at `BottomPanel.svelte:62-69`, which
enumerates fields explicitly — otherwise a popped-out logs window silently loses
the container selection.

`addTab()` does not deduplicate (unlike `session.openTab()`), so clicking the
same square twice opens two tabs. Matching existing behaviour rather than adding
dedupe logic.

The click target is the 14px wrapper rendered as a `<button>` with an
`aria-label` — a 10px target is below any usable hit size — and the handler calls
`stopPropagation()` so it does not also fire the row's navigate-to-detail.

## Tooltips

Native `title` attribute, not the shared `Tooltip.svelte`.

`packages/ui/src/lib/Tooltip.svelte:14` mounts a bits-ui `Tooltip.Provider` +
`Root` + `Portal` per instance. That is right for `ActionsToolbar`, which has six.
In a virtualized pod list it is 50 visible rows × 4 containers = 200 provider
trees, rebuilt on every scroll tick. `title` renders zero DOM, honours `\n`, and
survives virtualization for free. The cost is a ~1s delay and OS-default styling.

**Staleness caveat.** Rows are keyed by index (`DataTable.svelte:376`), so DOM
nodes are reused with new data as you scroll, and WebKit only re-reads `title` on
pointer movement — scrolling under a stationary cursor can show the previous
row's tooltip. This is pre-existing and table-wide: `Name`, `badge` and the
default cell branch all set `title` already, so the squares neither introduce nor
worsen it. Deferred rather than fixed here — re-keying rows on item identity
touches every resource list, which is out of proportion to a tooltip nicety.

If styled tooltips are wanted later, the fix is one portal-mounted tooltip driven
by a hover store — not 200 components.

Content is three lines, adapted per state, reusing `decodeExitCode()`:

```
longhorn-manager
running · ready · restarted ×3
Started at: 2026-07-28T14:03:11Z
```
```
csi-attacher
waiting · CrashLoopBackOff · restarted ×7
Last exit: OOMKilled (137) — SIGKILL (out of memory)
```
```
init-migrate
terminated · Completed (0) — success
Finished at: 2026-07-28T14:02:58Z
```

Line 1 is the container name. Line 2 is `<k8s state> · <detail> [· restarted ×N]`,
where detail is the waiting/terminated reason, or `ready`/`not ready` for running
containers. Line 3 is the relevant timestamp (`startedAt` for running,
`finishedAt` for terminated) in RFC 3339, omitted when there is none. For
`crashloop` and `failed`, `lastExit()` supplies an extra line decoded through
`decodeExitCode()`. Under P2 the second line reads `node unreachable`.

## Sorting

The column sorts by total container count, ascending or descending. Nothing else.

Sorting in `ResourceList.svelte:251` keys on the column's CEL expression,
stringified:

```js
const keyed = result.map((item) => ({item, key: String(evalExpr(col.expr, item) ?? "")}));
const an = Number.parseFloat(a.key);
```

An array-returning expr would stringify via `Array.prototype.join` — `"a,b"`, not
`"[object Object]"` — which is equally useless as an ordering. But the expr does
not have to be the render input: the cell template already has the full object in
scope (`{#snippet cell({item, column})}`, `ResourceList.svelte:591`), so the
`containers` renderer ignores `value` and derives from `item`. That frees `expr`
to be a plain number existing only to sort. `controlledBy` already sets the
precedent for a renderer that ignores its own `value`.

So `PodEnricher` writes one integer:

```go
_ = unstructured.SetNestedField(obj.Object, int64(total), "status", "containerCount")
```

where `total` is `len(spec.initContainers) + len(spec.containers) +
len(spec.ephemeralContainers)` — the number sorted by equals the number of
squares seen. Computing it in Go rather than as CEL `size(spec.containers) +
size(spec.initContainers)` avoids cel-js failing on pods with no
`initContainers` field, which is most of them.

## Architecture

Squares derive in Svelte; the sort scalar comes from Go.

**Why not derive squares in Go.** An enricher-written `status.containerSquares[]`
would ride every watch event for every pod forever — roughly 500 bytes per pod
per update through the Hub's 75ms coalescing and out over the Connect stream, on
a cluster that may hold thousands of pods. It would put presentation decisions
server-side, so restyling means redeploying Go, and in browser mode client and
server versions can diverge. It would not even remove duplicate logic:
`containerStateInfo()` already exists in TS and the detail view already uses it,
so both implementations would exist regardless.

**Why Svelte.** `containerStateInfo()`, `lastExit()` and `decodeExitCode()` are
already written and tested in `frontend/src/lib/kubernetes/containers.ts` from
the pod-death-forensics work. `status.containerStatuses` is already on the wire
(only `managedFields` is pruned), so payload is unchanged. The result is a pure
array-in/array-out function, the cheapest thing in this codebase to test, and it
shares a source of truth with the detail view rather than competing with it.

The trade accepted: derivation runs per visible row per render (bounded by
virtualization, memoized with `$derived`), and it is invisible to plugins.

**No proto change and no `buf generate`.** Descriptors ride as opaque JSON bytes
(`proto/klados/v1/resource.proto:23`); there is no renderType enum in the proto,
in `schemas/*.json`, or in Go — `Register()` only CEL-parses `Expr`
(`descriptor.go:107-113`). Adding a render type is three edits.

## Files

**Go**

- `internal/resource/descriptor.go` — add `RenderContainers RenderType = "containers"`.
- `internal/resource/enrichers/pod.go` — write `status.containerCount`.
- `internal/resource/enrichers/pod_test.go` — table tests for the count across
  the three groups, including absent `initContainers`/`ephemeralContainers`.
- `internal/resource/builtin.go` — add
  `{Name: "Containers", Expr: "status.containerCount", RenderType: RenderContainers, Width: 140}`
  to the pod descriptor, after `Ready`, visible by default.

**Frontend**

- `frontend/src/lib/kubernetes/containers.ts` — add `ContainerSquare` type,
  `containerSquares(obj)`, and `squareTooltip(square)`.
- `frontend/src/lib/__tests__/containers.test.ts` — extend.
- `frontend/src/lib/components/ContainerSquares.svelte` — new; renders the flex
  row, dividers, mask, `title` attributes and click handlers.
- `frontend/src/lib/components/ResourceList.svelte` — add a
  `{:else if col.renderType === 'containers'}` branch passing `item`.
- `frontend/src/lib/registry/index.ts` — add `"containers"` to the `RenderType`
  union (l.13).
- `frontend/src/lib/stores/bottom-panel.svelte.ts` — `container?: string` on
  `PanelTab`.
- `frontend/src/lib/components/BottomPanel.svelte` — forward `container` to
  `LogsPanel` as `initialContainer`, and include it in the `panel:init` payload
  (l.62-69).
- `frontend/src/lib/stores/columns.svelte.ts` — merge newly-added descriptor
  columns into a persisted `prefs.order` (see below).
- `packages/ui/src/lib/DataTable.svelte` — exclude this column from double-click
  auto-fit, or measure it from container count rather than `scrollWidth`.
- `frontend/src/lib/__tests__/ContainerSquares.svelte.test.ts` — new.
- `packages/ui/src/lib/theme.css` — three tokens, in all three blocks.

### Persisted column preferences

`columns.svelte.ts:53-57` computes `visibleNames` by filtering the persisted
`prefs.order`. Any user who has ever sorted, resized, pinned or reordered the pod
list has a non-empty `prefs.order` that predates this column, so the Containers
column would never appear for them — it would show up only in the column picker.
"Visible by default" would hold for fresh installs alone.

Fix: when loading prefs, append descriptor columns absent from `prefs.order` at
their descriptor position rather than dropping them.

## Testing

Red-green throughout: failing test first, confirm red, then implement.

**Go** (`testza`, table-driven over `unstructured` fixtures)

- Count sums all three groups.
- Count is correct when `initContainers` / `ephemeralContainers` are absent.
- Count is zero-safe for a pod with an empty spec.

**Frontend — `containerSquares()`** (vitest, pure function)

- Each of the eight states derives from its fixture.
- `unscheduled` overrides everything when `spec.nodeName` is empty.
- `NodeLost` yields `unscheduled` for every container despite running statuses.
- `deletionTimestamp` sets the `terminating` modifier without changing states.
- A scheduled pod with no status entries yields `creating`, not `unscheduled`.
- `running` + `ready: true` + `started: false` yields `starting`, not `healthy` —
  the startup-probe regression test.
- A restartable init container terminated with exit 143 in a `Succeeded` pod
  yields `completed`, not `failed` — the native-sidecar regression test.
- `terminated`/exit 0 under `restartPolicy: Always` yields `creating`, not
  `completed`.
- An unrecognised waiting reason yields `blocked`, not `creating` — the allowlist
  regression test.
- `CrashLoopBackOff` yields `crashloop`, not `creating` — the Lens bug.
- Order follows `spec` order when the status array is alphabetically sorted —
  the determinism regression test.
- Groups emit in init → main → ephemeral order.
- `restarted` is true iff `restartCount > 0`, across every state.

**Frontend — `ContainerSquares.svelte`**

- Renders one square per container across all three groups.
- Applies the expected class set per state.
- Emits the restart ring only when `restarted`.
- Renders group dividers only between groups, not before the first or after the
  last.
- `title` matches the three-line format for running, crashlooping and terminated
  containers.
- Clicking a square calls `addTab` with `kind: "logs"` and the right `container`,
  and does not propagate to the row handler.

**Frontend — column preferences**

- A persisted `prefs.order` predating the column still yields a visible
  Containers column.

## Deferred

- Eviction and other pod-level conditions.
- Styled (non-native) tooltips.
- Aligning `badgeClass()`'s blue `Running` with the green used here.
- A colourblind-safe palette variant. Replacing lime with violet helped: under
  deuteranopia and protanopia amber and green still collapse toward similar
  yellow-browns, but violet stays distinct, so one of the three transitional
  states survives where previously all three merged. Mitigated further because
  `Ready` and `Status` sit in the same row carrying the same information as text.
  A redundant channel (fill *level* — 25/60/100%) is the likeliest fix if the
  remaining amber/green pair proves a problem.
- A fourth transitional colour, if amber and green still prove too close for
  deuteranopia in practice.
- Dedupe in `addTab()` so repeat clicks reuse a tab.
- Re-keying virtualized rows on item identity, which would fix `title` staleness
  for every column at once.
