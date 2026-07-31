# Pod Containers Column

Date: 2026-08-01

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

## Non-goals

- Encoding pod-level conditions (`Terminating`, eviction) in the squares.
- Changing the existing `Ready` or `Status` columns.
- Sorting by health or severity. The column sorts by container count only.
- Styled tooltips. Native `title` for v1 (see Tooltips).

## State model

Eight distinct states, produced by ten rules. Derivation runs per container in
this order; the first match wins. Two states are reachable by two rules each.

| Rule | State | Condition |
|---|---|---|
| 1 | `unscheduled` | pod's `PodScheduled` condition is not `True` |
| 2 | `creating` | no status entry exists for this container yet |
| 3 | `completed` | `state.terminated` && `exitCode == 0` |
| 4 | `failed` | `state.terminated` && `exitCode != 0` |
| 5 | `healthy` | `state.running` && `ready == true` |
| 6 | `starting` | `state.running` (ready is false) |
| 7 | `crashloop` | `state.waiting` && `reason == "CrashLoopBackOff"` |
| 8 | `creating` | `state.waiting` && `reason` ∈ {`ContainerCreating`, `PodInitializing`, ``} |
| 9 | `blocked` | `state.waiting`, any other reason |
| 10 | `unscheduled` | no state field set at all (unknown) |

Rule 1 is pod-level and overrides everything: before a node is assigned no
kubelet owns the pod, so no `containerStatuses` exist. Squares are still drawn —
one per entry in the `spec` arrays — so the row shows how many containers to
expect.

Rule 2 covers the window after scheduling where the kubelet has not yet written
a status entry.

**Rule 8 is an allowlist, deliberately, and rule 9 is its catch-all.**
`state.waiting` carries both benign and fatal conditions, discriminated only by a
free-text `reason`. Only three reasons are benign; the failure side is long and
grows with each kubelet release
(`ImagePullBackOff`, `ErrImagePull`, `InvalidImageName`, `CreateContainerError`,
`CreateContainerConfigError`, `RunContainerError`, `StartError`,
`ImageInspectError`, `ErrImageNeverPull`, `ContainerStatusUnknown`, …).
Enumerating the good ones means an unrecognised future reason renders as a
problem. Enumerating the bad ones would mean it renders as healthy. Fail visible.

A separate boolean, `restarted`, is true when `restartCount > 0`. It composes
with any of the eight states.

Native sidecars (init containers with `restartPolicy: Always`) need no special
handling. A finished init container is `terminated`/`exitCode 0` → `completed`;
a running sidecar is `running`/`ready` → `healthy`. The encoding separates them
because their actual states differ.

## Visual encoding

Squares are 10×10px with `border-radius: 3px`.

Two orthogonal channels carry the state:

- **Fill** — a live process exists, or is expected to exist right now.
  **Hollow** — it does not.
- **Solid border** — settled, will not change on its own.
  **Dashed border** — still waiting on something external.

| State | Fill | Border | Reads as |
|---|---|---|---|
| `unscheduled` | hollow | dashed grey | no node yet |
| `creating` | amber | — | pulling image / creating |
| `starting` | lime | — | up, not ready |
| `healthy` | green | — | up and ready |
| `crashloop` | red | — | thrashing right now |
| `failed` | hollow | solid red | ran, died, done |
| `completed` | hollow | solid green | ran, exited 0 |
| `blocked` | hollow | dashed red | never started, stuck |

The happy path is a ramp — grey → amber → lime → green — so position on the ramp
*is* progress. It is learnable without a legend because it reads as one axis: the
square warms up and turns green as the container comes alive. Failures leave the
ramp entirely.

Filled red and hollow red are operationally different and worth the distinction:
filled red is thrashing now, hollow red already ended badly or never started.

### Restarts

`restarted` renders as a 1px amber ring outside the border box, via
`box-shadow: 0 0 0 1px`. `box-shadow` is a different CSS property from `border`,
so the ring composes with every row of the table above — filled or hollow,
dashed or solid — without contending for the border channel, which is already
carrying two dimensions here.

An amber ring on an amber `creating` fill merges visually. Accepted: the
combination is rare and the tooltip states the restart count.

### Palette

`theme.css` has no green, amber or lime. Three tokens are added, in both light
and dark blocks:

```css
--color-state-creating: #f59e0b;  /* amber */
--color-state-starting: #84cc16;  /* lime  */
--color-state-healthy:  #22c55e;  /* green */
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
**iterate the `spec` array and look up status by container name.** Status array
ordering is not contractually stable across kubelet versions; `spec` ordering is.
Deriving position from `spec` is what makes order deterministic regardless of
state, which is a hard requirement.

Groups are separated by a 1px `border-l` divider, not by a wider gap. Gaps
compress away under pressure (see below) and the boundary would vanish exactly
when the cell is crowded; a border cannot be compressed out of existence.

### Overflow

No cap, no truncation chip, no reordering. Gaps shrink to a floor, then the row
overflows and is clipped.

CSS `gap` is a fixed length and does not respond to flex pressure, so the slack
lives inside a shrinkable wrapper instead:

```html
<span class="flex items-center overflow-hidden">        <!-- cell, clips -->
  <span style="flex: 0 1 14px; min-width: 12px">        <!-- 14px → 12px, then stops -->
    <span class="w-2.5 h-2.5 rounded-[3px] shrink-0" /> <!-- 10px square, never shrinks -->
  </span>
</span>
```

Each wrapper rests at 14px (10px square + 4px slack) and compresses to a 12px
floor (2px slack). Past that flexbox refuses to shrink further, the row overflows
its cell, and `overflow: hidden` clips it. No JS, no measurement.

A permanent 8px fade mask sits on the cell's right edge:

```css
mask-image: linear-gradient(to right, black calc(100% - 8px), transparent);
```

When the squares do not reach the edge it is invisible. When they do, the last
one fades rather than being cut mid-square, so "there is more here" stays legible
without a cap or a chip.

## Tooltips

Native `title` attribute, not the shared `Tooltip.svelte`.

`packages/ui/src/lib/Tooltip.svelte:14` mounts a bits-ui `Tooltip.Provider` +
`Root` + `Portal` per instance. That is right for `ActionsToolbar`, which has six.
In a virtualized pod list it is 50 visible rows × 4 containers = 200 provider
trees, rebuilt on every scroll tick. `title` renders zero DOM, honours `\n`, and
survives virtualization for free. The cost is a ~1s delay and OS-default styling.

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
Last exit: OOMKilled (137 — out of memory)
```
```
init-migrate
terminated · Completed (exit 0)
Finished at: 2026-07-28T14:02:58Z
```

Line 1 is the container name. Line 2 is `<k8s state> · <detail> [· restarted ×N]`,
where detail is the waiting/terminated reason, or `ready`/`not ready` for running
containers. Line 3 is the relevant timestamp (`startedAt` for running,
`finishedAt` for terminated) in RFC 3339, omitted when there is none. For
`crashloop` and `failed`, `lastExit()` supplies an extra line decoded through
`decodeExitCode()`.

## Sorting

The column sorts by total container count, ascending or descending. Nothing else.

This needs a mechanism note. Sorting in `ResourceList.svelte:251` keys on the
column's CEL expression, stringified:

```js
const keyed = result.map((item) => ({item, key: String(evalExpr(col.expr, item) ?? "")}));
const an = Number.parseFloat(a.key);
```

A column whose `expr` returns an array sorts every row under `"[object Object]"` —
a stable no-op. But the expr does not have to be the render input: the cell
template already has the full object in scope (`<HealthBadge obj={item} />`,
line 597), so the `containers` renderer ignores `value` and derives from `item`.
That frees `expr` to be a plain number existing only to sort. `controlledBy`
already sets the precedent for a renderer that interprets its own input.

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

**Why Svelte.** `groupContainers()`, `containerStateInfo()`, `lastExit()` and
`decodeExitCode()` are already written and tested in
`frontend/src/lib/kubernetes/containers.ts` from the pod-death-forensics work.
`status.containerStatuses` is already on the wire, so payload is unchanged. The
result is a pure array-in/array-out function, the cheapest thing in this codebase
to test, and it shares a source of truth with the detail view rather than
competing with it.

The trade accepted: derivation runs per visible row per render (bounded by
virtualization, memoized with `$derived`), and it is invisible to plugins.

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
  row, dividers, mask and `title` attributes.
- `frontend/src/lib/components/ResourceList.svelte` — add a
  `{:else if col.renderType === 'containers'}` branch passing `item`.
- `frontend/src/lib/registry/index.ts` — add `"containers"` to the `RenderType`
  union.
- `frontend/src/lib/__tests__/ContainerSquares.svelte.test.ts` — new.
- `packages/ui/src/lib/theme.css` — three tokens, light and dark.

## Testing

Red-green throughout: failing test first, confirm red, then implement.

**Go** (`testza`, table-driven over `unstructured` fixtures)

- Count sums all three groups.
- Count is correct when `initContainers` / `ephemeralContainers` are absent.
- Count is zero-safe for a pod with an empty spec.

**Frontend — `containerSquares()`** (vitest, pure function)

- Each of the eight states derives from its fixture.
- `unscheduled` overrides everything when `PodScheduled` is not `True`.
- A scheduled pod with no status entries yields `creating`, not `unscheduled`.
- An unrecognised waiting reason yields `blocked`, not `creating` — the allowlist
  regression test.
- `CrashLoopBackOff` yields `crashloop`, not `creating` — the Lens bug.
- Order follows `spec` order when the status array is shuffled — the determinism
  regression test.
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

## Deferred

- Pod-level `Terminating` state in the squares.
- Styled (non-native) tooltips.
- Aligning `badgeClass()`'s blue `Running` with the green ramp.
- A colourblind-safe palette variant. The amber/lime/green ramp is the classic
  deuteranopia trap; it is mitigated here because `Ready` and `Status` sit in the
  same row carrying the same information as text, but the ramp does not stand
  alone for those users.
