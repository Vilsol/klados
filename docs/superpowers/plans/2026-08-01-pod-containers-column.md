# Pod Containers Column Implementation Plan

> **Status: a plan of 2026-08-01, kept as a record.** Built: `internal/resource/enrichers/pod_containers.go`, `CellContainers.svelte`. Do not carry it out again.

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a Containers column to the pod list rendering one small coloured square per container, encoding eight derived states, with hover tooltips and click-to-logs.

**Architecture:** Per-square state derives in the frontend from data already on the wire (`frontend/src/lib/kubernetes/containers.ts`), reusing the pod-death-forensics helpers. Go contributes exactly one integer, `status.containerCount`, which exists solely as the column's sort key — the table sorts on the CEL expression's stringified value, so it must be a scalar. A new `containers` renderType ignores that value and derives from the row object instead.

**Tech Stack:** Go 1.26 + `unstructured` + testza; Svelte 5 runes + Tailwind v4 + vitest.

**Spec:** `docs/superpowers/specs/2026-08-01-pod-containers-column-design.md`

---

### Task 1: Go — container count and descriptor column

**Files:**
- Modify: `internal/resource/descriptor.go:13-17`
- Modify: `internal/resource/enrichers/pod.go`
- Modify: `internal/resource/builtin.go:16`
- Test: `internal/resource/enrichers/pod_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/resource/enrichers/pod_test.go`:

```go
func TestPodEnricherContainerCount(t *testing.T) {
	tests := []struct {
		name     string
		spec     map[string]any
		expected int64
	}{
		{
			name: "sums all three groups",
			spec: map[string]any{
				"initContainers":      []any{map[string]any{"name": "init-a"}},
				"containers":          []any{map[string]any{"name": "app"}, map[string]any{"name": "sidecar"}},
				"ephemeralContainers": []any{map[string]any{"name": "debug"}},
			},
			expected: 4,
		},
		{
			name:     "absent init and ephemeral",
			spec:     map[string]any{"containers": []any{map[string]any{"name": "app"}}},
			expected: 1,
		},
		{
			name:     "empty spec",
			spec:     map[string]any{},
			expected: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			obj := &unstructured.Unstructured{Object: map[string]any{"spec": tt.spec}}
			e := &PodEnricher{}
			testza.AssertNoError(t, e.Enrich("ctx", obj))

			got, found, err := unstructured.NestedInt64(obj.Object, "status", "containerCount")
			testza.AssertNoError(t, err)
			testza.AssertTrue(t, found)
			testza.AssertEqual(t, tt.expected, got)
		})
	}
}
```

- [ ] **Step 2: Run it and confirm red**

Run: `go test ./internal/resource/enrichers/ -run TestPodEnricherContainerCount -v`
Expected: FAIL — `containerCount` not found.

- [ ] **Step 3: Add the render type**

In `internal/resource/descriptor.go`, extend the const block:

```go
const (
	RenderText       RenderType = "text"
	RenderBadge      RenderType = "badge"
	RenderAge        RenderType = "age"
	RenderProgress   RenderType = "progress"
	RenderContainers RenderType = "containers"
)
```

- [ ] **Step 4: Write the count in PodEnricher**

In `internal/resource/enrichers/pod.go`, immediately before the final `return nil`:

```go
	specInit, _, _ := unstructured.NestedSlice(obj.Object, "spec", "initContainers")
	specMain, _, _ := unstructured.NestedSlice(obj.Object, "spec", "containers")
	specEph, _, _ := unstructured.NestedSlice(obj.Object, "spec", "ephemeralContainers")
	count := int64(len(specInit) + len(specMain) + len(specEph))
	_ = unstructured.SetNestedField(obj.Object, count, "status", "containerCount")
```

- [ ] **Step 5: Add the column**

In `internal/resource/builtin.go`, in the pods descriptor, insert directly after the `Ready` column (line 16):

```go
			{Name: "Containers", Expr: "status.containerCount", RenderType: RenderContainers, Width: 140},
```

- [ ] **Step 6: Run the full Go suite and commit**

Run: `go test ./internal/resource/... -v`
Expected: PASS.

```bash
git add internal/resource/
git commit -m "feat(resource): container count and Containers column descriptor"
```

---

### Task 2: Frontend — containerSquares() derivation

The heart of the feature. A pure function; all eight states and both pod-level overrides.

**Files:**
- Modify: `frontend/src/lib/kubernetes/containers.ts`
- Test: `frontend/src/lib/__tests__/containers.test.ts`

- [ ] **Step 1: Write the failing tests**

Append to `frontend/src/lib/__tests__/containers.test.ts` (add `containerSquares` to the existing import from `$lib/kubernetes/containers`):

```ts
const running = (name: string, ready = true, extra: Record<string, unknown> = {}) => ({
  name, ready, restartCount: 0, state: {running: {startedAt: "2026-07-28T14:03:11Z"}}, ...extra,
});
const waiting = (name: string, reason: string, extra: Record<string, unknown> = {}) => ({
  name, ready: false, restartCount: 0, state: {waiting: {reason}}, ...extra,
});
const terminated = (name: string, exitCode: number, extra: Record<string, unknown> = {}) => ({
  name, ready: false, restartCount: 0,
  state: {terminated: {exitCode, reason: exitCode === 0 ? "Completed" : "Error", finishedAt: "2026-07-28T14:02:58Z"}},
  ...extra,
});
const pod = (spec: Record<string, unknown>, status: Record<string, unknown> = {}, metadata: Record<string, unknown> = {}) => ({
  metadata, spec: {nodeName: "node-1", restartPolicy: "Always", ...spec}, status,
});

describe("containerSquares", () => {
  it("derives healthy, starting, crashloop, blocked and creating", () => {
    const obj = pod(
      {containers: [{name: "a"}, {name: "b"}, {name: "c"}, {name: "d"}, {name: "e"}]},
      {containerStatuses: [
        running("a"), running("b", false),
        waiting("c", "CrashLoopBackOff"), waiting("d", "ImagePullBackOff"), waiting("e", "ContainerCreating"),
      ]},
    );
    expect(containerSquares(obj).squares.map((s) => s.state))
      .toEqual(["healthy", "starting", "crashloop", "blocked", "creating"]);
  });

  it("derives completed and failed when settled", () => {
    const obj = pod(
      {containers: [{name: "ok"}, {name: "bad"}], restartPolicy: "Never"},
      {containerStatuses: [terminated("ok", 0), terminated("bad", 1)]},
    );
    expect(containerSquares(obj).squares.map((s) => s.state)).toEqual(["completed", "failed"]);
  });

  it("treats an empty nodeName as unscheduled for every container", () => {
    const obj = pod({nodeName: "", containers: [{name: "a"}, {name: "b"}]});
    expect(containerSquares(obj).squares.map((s) => s.state)).toEqual(["unscheduled", "unscheduled"]);
  });

  it("treats NodeLost as unscheduled despite running statuses", () => {
    const obj = pod({containers: [{name: "a"}]}, {reason: "NodeLost", containerStatuses: [running("a")]});
    const {squares} = containerSquares(obj);
    expect(squares[0].state).toBe("unscheduled");
    expect(squares[0].nodeLost).toBe(true);
  });

  it("flags terminating without changing states", () => {
    const obj = pod({containers: [{name: "a"}]}, {phase: "Running", containerStatuses: [running("a")]},
      {deletionTimestamp: "2026-07-28T14:05:00Z"});
    const result = containerSquares(obj);
    expect(result.terminating).toBe(true);
    expect(result.squares[0].state).toBe("healthy");
  });

  it("yields creating when scheduled but no status has been written", () => {
    const obj = pod({containers: [{name: "a"}]});
    expect(containerSquares(obj).squares[0].state).toBe("creating");
  });

  it("yields starting when ready is true but started is false", () => {
    const obj = pod({containers: [{name: "a"}]},
      {containerStatuses: [running("a", true, {started: false})]});
    expect(containerSquares(obj).squares[0].state).toBe("starting");
  });

  it("yields completed for a sidecar SIGTERMed during shutdown", () => {
    const obj = pod(
      {initContainers: [{name: "sidecar", restartPolicy: "Always"}], containers: [{name: "job"}]},
      {phase: "Succeeded",
       initContainerStatuses: [terminated("sidecar", 143)],
       containerStatuses: [terminated("job", 0)]},
    );
    expect(containerSquares(obj).squares.map((s) => s.state)).toEqual(["completed", "completed"]);
  });

  it("yields creating for a clean exit under restartPolicy Always", () => {
    const obj = pod({containers: [{name: "a"}]}, {phase: "Running", containerStatuses: [terminated("a", 0)]});
    expect(containerSquares(obj).squares[0].state).toBe("creating");
  });

  it("treats an unrecognised waiting reason as blocked", () => {
    const obj = pod({containers: [{name: "a"}]},
      {containerStatuses: [waiting("a", "SomeFutureKubeletReason")]});
    expect(containerSquares(obj).squares[0].state).toBe("blocked");
  });

  it("follows spec order when kubelet sorted statuses alphabetically", () => {
    const obj = pod(
      {containers: [{name: "zebra"}, {name: "alpha"}]},
      {containerStatuses: [running("alpha"), running("zebra", false)]},
    );
    const {squares} = containerSquares(obj);
    expect(squares.map((s) => s.name)).toEqual(["zebra", "alpha"]);
    expect(squares.map((s) => s.state)).toEqual(["starting", "healthy"]);
  });

  it("emits groups in init, main, ephemeral order", () => {
    const obj = pod({
      initContainers: [{name: "i"}], containers: [{name: "m"}], ephemeralContainers: [{name: "e"}],
    });
    expect(containerSquares(obj).squares.map((s) => s.group)).toEqual(["init", "main", "ephemeral"]);
  });

  it("marks restarted from restartCount", () => {
    const obj = pod({containers: [{name: "a"}, {name: "b"}]},
      {containerStatuses: [running("a", true, {restartCount: 3}), running("b")]});
    const {squares} = containerSquares(obj);
    expect(squares[0].restarted).toBe(true);
    expect(squares[0].restarts).toBe(3);
    expect(squares[1].restarted).toBe(false);
  });
});
```

- [ ] **Step 2: Run and confirm red**

Run: `cd frontend && npx vitest run src/lib/__tests__/containers.test.ts`
Expected: FAIL — `containerSquares is not a function`.

- [ ] **Step 3: Implement**

Append to `frontend/src/lib/kubernetes/containers.ts`:

```ts
export type SquareState =
  | "unscheduled" | "creating" | "starting" | "healthy"
  | "crashloop" | "failed" | "completed" | "blocked";

export type SquareGroup = "init" | "main" | "ephemeral";

export interface ContainerSquare {
  name: string;
  group: SquareGroup;
  state: SquareState;
  restarts: number;
  restarted: boolean;
  nodeLost: boolean;
  status?: KubernetesResource;
}

export interface ContainerSquaresResult {
  squares: ContainerSquare[];
  terminating: boolean;
}

// Only these waiting reasons are benign. Everything else — including reasons
// added by future kubelet releases — renders as a problem, deliberately.
const BENIGN_WAITING = new Set(["ContainerCreating", "PodInitializing", ""]);

function statusesByName(list: KubernetesResource[] | undefined): Map<string, KubernetesResource> {
  const map = new Map<string, KubernetesResource>();
  for (const s of list ?? []) {
    if (typeof s?.name === "string") map.set(s.name, s);
  }
  return map;
}

interface StateCtx {
  restartPolicy: string;
  terminal: boolean;
  shuttingDown: boolean;
  restartableInit: boolean;
}

function squareState(cs: KubernetesResource | undefined, ctx: StateCtx): SquareState {
  if (!cs) return "creating";

  const term = cs.state?.terminated;
  if (term) {
    // Restartable init containers are SIGTERMed last, so a non-zero exit during
    // shutdown is normal, not a failure.
    if (ctx.restartableInit && ctx.shuttingDown) return "completed";
    const exit = Number(term.exitCode ?? 0);
    const settled =
      ctx.terminal ||
      ctx.restartPolicy === "Never" ||
      (ctx.restartPolicy === "OnFailure" && exit === 0);
    if (!settled) return "creating";
    return exit === 0 ? "completed" : "failed";
  }

  if (cs.state?.running) {
    // `started` is false while a startupProbe is still failing, even though
    // kubelet sets ready=true when no readinessProbe is defined.
    return cs.ready === true && cs.started !== false ? "healthy" : "starting";
  }

  const wait = cs.state?.waiting;
  if (wait) {
    const reason = String(wait.reason ?? "");
    if (reason === "CrashLoopBackOff") return "crashloop";
    return BENIGN_WAITING.has(reason) ? "creating" : "blocked";
  }

  return "unscheduled";
}

export function containerSquares(obj: KubernetesResource | undefined): ContainerSquaresResult {
  const spec = obj?.spec ?? {};
  const status = obj?.status ?? {};
  const phase = String(status.phase ?? "");
  const terminal = phase === "Succeeded" || phase === "Failed";
  const deleting = Boolean(obj?.metadata?.deletionTimestamp);
  const nodeLost = String(status.reason ?? "") === "NodeLost";
  const unscheduled = !spec.nodeName || nodeLost;

  const ctxBase = {
    restartPolicy: String(spec.restartPolicy ?? "Always"),
    terminal,
    shuttingDown: terminal || deleting,
  };

  const groups: {group: SquareGroup; specs: KubernetesResource[]; statuses: Map<string, KubernetesResource>}[] = [
    {group: "init", specs: spec.initContainers ?? [], statuses: statusesByName(status.initContainerStatuses)},
    {group: "main", specs: spec.containers ?? [], statuses: statusesByName(status.containerStatuses)},
    {group: "ephemeral", specs: spec.ephemeralContainers ?? [], statuses: statusesByName(status.ephemeralContainerStatuses)},
  ];

  const squares: ContainerSquare[] = [];
  for (const {group, specs, statuses} of groups) {
    // Iterate spec, not status: kubelet sorts main container statuses
    // alphabetically, so status order is guaranteed to differ from the manifest.
    for (const c of specs) {
      const name = String(c?.name ?? "");
      const cs = statuses.get(name);
      const restarts = Number(cs?.restartCount ?? 0);
      squares.push({
        name,
        group,
        restarts,
        restarted: restarts > 0,
        nodeLost,
        status: cs,
        state: unscheduled
          ? "unscheduled"
          : squareState(cs, {...ctxBase, restartableInit: group === "init" && c?.restartPolicy === "Always"}),
      });
    }
  }

  return {squares, terminating: deleting && !terminal};
}
```

- [ ] **Step 4: Run and confirm green, then commit**

Run: `cd frontend && npx vitest run src/lib/__tests__/containers.test.ts`
Expected: PASS, all 13 new cases.

```bash
git add frontend/src/lib/kubernetes/containers.ts frontend/src/lib/__tests__/containers.test.ts
git commit -m "feat(kubernetes): containerSquares state derivation"
```

---

### Task 3: Frontend — squareTooltip()

**Files:**
- Modify: `frontend/src/lib/kubernetes/containers.ts`
- Test: `frontend/src/lib/__tests__/containers.test.ts`

- [ ] **Step 1: Write the failing tests**

Append to `frontend/src/lib/__tests__/containers.test.ts` (helpers from Task 2 are in scope):

```ts
describe("squareTooltip", () => {
  const squareFor = (obj: ReturnType<typeof pod>, i = 0) => containerSquares(obj).squares[i];

  it("names the container, state, readiness and start time", () => {
    const obj = pod({containers: [{name: "longhorn-manager"}]},
      {containerStatuses: [running("longhorn-manager", true, {restartCount: 3})]});
    const text = squareTooltip(squareFor(obj));
    expect(text.split("\n")[0]).toBe("longhorn-manager");
    expect(text).toContain("running · ready · restarted ×3");
    expect(text).toContain("Started at: 2026-07-28T14:03:11Z");
  });

  it("reports the waiting reason and decodes the last exit", () => {
    const obj = pod({containers: [{name: "csi-attacher"}]}, {containerStatuses: [
      waiting("csi-attacher", "CrashLoopBackOff", {
        restartCount: 7,
        lastState: {terminated: {exitCode: 137, reason: "OOMKilled"}},
      }),
    ]});
    const text = squareTooltip(squareFor(obj));
    expect(text).toContain("waiting · CrashLoopBackOff · restarted ×7");
    expect(text).toContain("Last exit:");
    expect(text).toContain("137");
  });

  it("reports terminated containers with their finish time", () => {
    const obj = pod({containers: [{name: "init-migrate"}], restartPolicy: "Never"},
      {containerStatuses: [terminated("init-migrate", 0)]});
    const text = squareTooltip(squareFor(obj));
    expect(text).toContain("terminated ·");
    expect(text).toContain("Finished at: 2026-07-28T14:02:58Z");
  });

  it("says node unreachable when the node is lost", () => {
    const obj = pod({containers: [{name: "a"}]}, {reason: "NodeLost", containerStatuses: [running("a")]});
    expect(squareTooltip(squareFor(obj))).toContain("node unreachable");
  });

  it("says no node assigned when unscheduled", () => {
    const obj = pod({nodeName: "", containers: [{name: "a"}]});
    expect(squareTooltip(squareFor(obj))).toContain("no node assigned");
  });
});
```

- [ ] **Step 2: Run and confirm red**

Run: `cd frontend && npx vitest run src/lib/__tests__/containers.test.ts -t squareTooltip`
Expected: FAIL — `squareTooltip is not a function`.

- [ ] **Step 3: Implement**

Append to `frontend/src/lib/kubernetes/containers.ts`:

```ts
// decodeExitCode returns only an explanation ("SIGKILL (out of memory)"), never
// the code or the reason, but the numeric code is what people search for — so
// compose all three here.
function exitSummary(code: number, reason?: string): string {
  const decoded = decodeExitCode(code, reason);
  const head = reason ? `${reason} (${code})` : `exit ${code}`;
  // decodeExitCode falls back to `exit N` for codes it has no gloss for;
  // appending that to `exit N` would just stutter.
  return decoded === `exit ${code}` ? head : `${head} — ${decoded}`;
}

export function squareTooltip(sq: ContainerSquare): string {
  const suffix = sq.restarted ? ` · restarted ×${sq.restarts}` : "";
  const lines = [sq.name];

  if (sq.nodeLost) {
    lines.push(`node unreachable${suffix}`);
    return lines.join("\n");
  }
  if (!sq.status) {
    lines.push(sq.state === "unscheduled" ? `no node assigned${suffix}` : `waiting · ContainerCreating${suffix}`);
    return lines.join("\n");
  }

  const info = containerStateInfo(sq.status);
  const exit = lastExit(sq.status);

  if (info.kind === "running") {
    const ready = sq.status.ready === true && sq.status.started !== false ? "ready" : "not ready";
    lines.push(`running · ${ready}${suffix}`);
    if (info.since) lines.push(`Started at: ${info.since}`);
  } else if (info.kind === "terminated") {
    lines.push(`terminated · ${exitSummary(info.exitCode ?? 0, info.label)}${suffix}`);
    const finishedAt = sq.status.state?.terminated?.finishedAt;
    if (finishedAt) lines.push(`Finished at: ${finishedAt}`);
  } else if (info.kind === "waiting") {
    lines.push(`waiting · ${info.label}${suffix}`);
  } else {
    lines.push(`unknown${suffix}`);
  }

  if (info.kind !== "terminated" && exit) {
    lines.push(`Last exit: ${exitSummary(exit.exitCode, exit.reason)}`);
  }
  return lines.join("\n");
}
```

- [ ] **Step 4: Run, confirm green, commit**

Run: `cd frontend && npx vitest run src/lib/__tests__/containers.test.ts`
Expected: PASS.

```bash
git add frontend/src/lib/kubernetes/containers.ts frontend/src/lib/__tests__/containers.test.ts
git commit -m "feat(kubernetes): squareTooltip"
```

---

### Task 4: Theme tokens

**Files:**
- Modify: `packages/ui/src/lib/theme.css`

- [ ] **Step 1: Add the three tokens to all three blocks**

`theme.css` has an `@theme { … }` block (light), a `.dark { … }` block, and an
`@media (prefers-color-scheme: dark) { … }` block. The same three lines go in
**all three** — the ramp keeps identical hues in light and dark:

```css
  --color-state-creating: #f59e0b;
  --color-state-starting: #84cc16;
  --color-state-healthy: #22c55e;
```

Because they live in `@theme`, Tailwind generates `bg-state-creating`,
`border-state-healthy` and friends — the same mechanism behind the existing
`bg-accent` / `text-fg` utilities.

- [ ] **Step 2: Verify and commit**

Run: `cd frontend && pnpm check`
Expected: no new errors.

```bash
git add packages/ui/src/lib/theme.css
git commit -m "feat(ui): container state palette tokens"
```

---

### Task 5: ContainerSquares component

**Files:**
- Create: `frontend/src/lib/components/ContainerSquares.svelte`
- Test: `frontend/src/lib/__tests__/ContainerSquares.svelte.test.ts`

- [ ] **Step 1: Write the failing tests**

Create `frontend/src/lib/__tests__/ContainerSquares.svelte.test.ts`:

```ts
import {describe, it, expect, vi, beforeEach} from "vitest";
import {render} from "@testing-library/svelte";

const {mockAddTab} = vi.hoisted(() => ({mockAddTab: vi.fn()}));

vi.mock("$lib/stores/bottom-panel.svelte", () => ({
  bottomPanelStore: {addTab: mockAddTab},
}));

import ContainerSquares from "$lib/components/ContainerSquares.svelte";

const podObj = {
  metadata: {name: "mypod", namespace: "default"},
  spec: {
    nodeName: "node-1",
    restartPolicy: "Always",
    initContainers: [{name: "init-a"}],
    containers: [{name: "app"}, {name: "sidecar"}],
    ephemeralContainers: [{name: "debug"}],
  },
  status: {
    phase: "Running",
    initContainerStatuses: [
      {name: "init-a", ready: false, restartCount: 0, state: {terminated: {exitCode: 0, reason: "Completed"}}},
    ],
    containerStatuses: [
      {name: "app", ready: true, restartCount: 0, state: {running: {startedAt: "2026-07-28T14:03:11Z"}}},
      {name: "sidecar", ready: true, restartCount: 2, state: {running: {startedAt: "2026-07-28T14:03:11Z"}}},
    ],
    ephemeralContainerStatuses: [
      {name: "debug", ready: false, restartCount: 0, state: {waiting: {reason: "ImagePullBackOff"}}},
    ],
  },
};

const props = {obj: podObj, ctxName: "ctx", gvr: "core.v1.pods"};

describe("ContainerSquares", () => {
  beforeEach(() => mockAddTab.mockClear());

  it("renders one button per container across all groups", () => {
    const {container} = render(ContainerSquares, {props});
    expect(container.querySelectorAll("button[data-container]")).toHaveLength(4);
  });

  it("applies the state class for each container", () => {
    const {container} = render(ContainerSquares, {props});
    const squares = [...container.querySelectorAll("button[data-container] > span")];
    expect(squares[0].className).toContain("border-state-healthy"); // init-a completed
    expect(squares[1].className).toContain("bg-state-healthy"); // app healthy
    expect(squares[3].className).toContain("border-destructive"); // debug blocked
  });

  it("emits the restart ring only for restarted containers", () => {
    const {container} = render(ContainerSquares, {props});
    const rings = [...container.querySelectorAll("button[data-container] > span")]
      .map((s) => (s as HTMLElement).style.boxShadow);
    expect(rings[1]).toBe("");
    expect(rings[2]).not.toBe("");
  });

  it("renders a divider between groups but not at the ends", () => {
    const {container} = render(ContainerSquares, {props});
    expect(container.querySelectorAll("[data-divider]")).toHaveLength(2);
  });

  it("puts the tooltip on the title attribute", () => {
    const {container} = render(ContainerSquares, {props});
    const app = container.querySelector('button[data-container="app"]');
    expect(app?.getAttribute("title")).toContain("app\nrunning · ready");
  });

  it("dims the strip while terminating", () => {
    const terminatingPod = {...podObj, metadata: {...podObj.metadata, deletionTimestamp: "2026-07-28T14:05:00Z"}};
    const {container} = render(ContainerSquares, {props: {...props, obj: terminatingPod}});
    expect((container.firstElementChild as HTMLElement).style.opacity).toBe("0.6");
  });

  it("opens a logs tab for the clicked container without propagating", () => {
    const {container} = render(ContainerSquares, {props});
    const button = container.querySelector('button[data-container="sidecar"]') as HTMLButtonElement;
    const rowClick = vi.fn();
    container.addEventListener("click", rowClick);
    button.click();

    expect(mockAddTab).toHaveBeenCalledOnce();
    expect(mockAddTab.mock.calls[0][0]).toMatchObject({
      kind: "logs", container: "sidecar", ctxName: "ctx", namespace: "default", name: "mypod",
    });
    expect(rowClick).not.toHaveBeenCalled();
  });

  it("publishes an autofit width hint", () => {
    const {container} = render(ContainerSquares, {props});
    expect(container.querySelector("[data-autofit-width]")?.getAttribute("data-autofit-width")).toBe("64");
  });
});
```

- [ ] **Step 2: Run and confirm red**

Run: `cd frontend && npx vitest run src/lib/__tests__/ContainerSquares.svelte.test.ts`
Expected: FAIL — module not found.

- [ ] **Step 3: Implement the component**

Create `frontend/src/lib/components/ContainerSquares.svelte`:

```svelte
<script lang="ts">
  import {containerSquares, squareTooltip, type SquareState} from "$lib/kubernetes/containers";
  import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
  import type {KubernetesResource} from "$lib/kubernetes/types";

  let {obj, ctxName, gvr}: {obj: KubernetesResource; ctxName: string; gvr: string} = $props();

  const result = $derived(containerSquares(obj));

  // Fill = a live process is expected right now; hollow = it is not.
  // Solid border = settled; dashed = still waiting on something external.
  const STATE_CLASS: Record<SquareState, string> = {
    unscheduled: "border border-dashed border-muted",
    creating: "bg-state-creating",
    starting: "bg-state-starting",
    healthy: "bg-state-healthy",
    crashloop: "bg-destructive",
    failed: "border border-solid border-destructive",
    completed: "border border-solid border-state-healthy",
    blocked: "border border-dashed border-destructive",
  };

  const WRAPPER = 14;
  const DIVIDER = 5;

  const groupCount = $derived(new Set(result.squares.map((s) => s.group)).size);
  const autofitWidth = $derived(result.squares.length * WRAPPER + Math.max(0, groupCount - 1) * DIVIDER + 10);

  function openLogs(container: string, e: MouseEvent) {
    e.stopPropagation();
    bottomPanelStore.addTab({
      kind: "logs",
      container,
      resourceKind: "Pod",
      resourceName: String(obj?.metadata?.name ?? ""),
      ctxName,
      gvr,
      namespace: String(obj?.metadata?.namespace ?? ""),
      name: String(obj?.metadata?.name ?? ""),
      obj: obj as Record<string, unknown>,
    });
  }
</script>

<div
  class="flex items-center h-4 px-px overflow-hidden"
  style:opacity={result.terminating ? "0.6" : undefined}
  style:-webkit-mask-image="linear-gradient(to right, black calc(100% - 8px), transparent)"
  style:mask-image="linear-gradient(to right, black calc(100% - 8px), transparent)"
  data-autofit-width={autofitWidth}
>
  {#each result.squares as sq, i (sq.group + "/" + sq.name)}
    {#if i > 0 && result.squares[i - 1].group !== sq.group}
      <span data-divider class="self-stretch border-l border-border mx-0.5 shrink-0"></span>
    {/if}
    <button
      type="button"
      data-container={sq.name}
      title={squareTooltip(sq)}
      aria-label="{sq.name}: {sq.state}"
      class="flex items-center justify-start bg-transparent p-0 cursor-pointer"
      style="flex: 0 1 {WRAPPER}px; min-width: 13px"
      onclick={(e) => openLogs(sq.name, e)}
    >
      <span
        class="block w-2.5 h-2.5 rounded-[3px] shrink-0 {STATE_CLASS[sq.state]}"
        style:box-shadow={sq.restarted ? "0 0 0 1px var(--color-state-creating)" : undefined}
      ></span>
    </button>
  {/each}
</div>
```

- [ ] **Step 4: Run, confirm green, commit**

Run: `cd frontend && npx vitest run src/lib/__tests__/ContainerSquares.svelte.test.ts`
Expected: PASS, 8 cases.

```bash
git add frontend/src/lib/components/ContainerSquares.svelte frontend/src/lib/__tests__/ContainerSquares.svelte.test.ts
git commit -m "feat(frontend): ContainerSquares component"
```

---

### Task 6: Bottom panel carries a container

`PanelTab` has no container field, so Task 5's `addTab` call currently drops it.

**Files:**
- Modify: `frontend/src/lib/stores/bottom-panel.svelte.ts:5-17`
- Modify: `frontend/src/lib/components/BottomPanel.svelte:62-69` and the `logs` render branch
- Test: `frontend/src/lib/__tests__/BottomPanel.svelte.test.ts`

- [ ] **Step 1: Write the failing test**

Append to the existing `describe` in `frontend/src/lib/__tests__/BottomPanel.svelte.test.ts`:

```ts
  it("includes the container in the panel:init payload", async () => {
    const {Events} = await import("@wailsio/runtime");
    const emit = vi.mocked(Events.Emit);
    emit.mockClear();

    bottomPanelStore.addTab({
      kind: "logs", container: "sidecar", resourceKind: "Pod", resourceName: "mypod",
      ctxName: "ctx", gvr: "core.v1.pods", namespace: "default", name: "mypod", obj: {},
    });
    const id = bottomPanelStore.tabs.at(-1)!.id;

    render(BottomPanel);
    await tick();

    // The pop-out handshake replays panel:init when the window reports ready.
    const readyHandler = vi.mocked(Events.On).mock.calls.find((c) => c[0] === "panel:ready")?.[1];
    readyHandler?.({data: id});
    await tick();

    const init = emit.mock.calls.find((c) => String(c[0]).startsWith("panel:init:"));
    expect(init?.[1]).toMatchObject({container: "sidecar"});
  });
```

- [ ] **Step 2: Run and confirm red**

Run: `cd frontend && npx vitest run src/lib/__tests__/BottomPanel.svelte.test.ts`
Expected: FAIL — `container` absent from the payload (and a type error on `addTab`).

- [ ] **Step 3: Add the field**

In `frontend/src/lib/stores/bottom-panel.svelte.ts`, add to `PanelTab` after `name`:

```ts
  /** Preselected container for logs/terminal panels. */
  container?: string;
```

- [ ] **Step 4: Forward it in BottomPanel**

In `frontend/src/lib/components/BottomPanel.svelte`, add to the `panel:init` payload object (the block at lines 62-69, after `name: tab.name,`):

```js
        container: tab.container,
```

And in the content area, change the logs branch to pass it through:

```svelte
            {#if tab.kind === 'logs'}
              <LogsPanel obj={tab.obj} ctxName={tab.ctxName} namespace={tab.namespace} name={tab.name} initialContainer={tab.container ?? ''} />
```

- [ ] **Step 5: Run, confirm green, commit**

Run: `cd frontend && npx vitest run src/lib/__tests__/BottomPanel.svelte.test.ts`
Expected: PASS.

```bash
git add frontend/src/lib/stores/bottom-panel.svelte.ts frontend/src/lib/components/BottomPanel.svelte frontend/src/lib/__tests__/BottomPanel.svelte.test.ts
git commit -m "feat(panels): carry a preselected container on panel tabs"
```

---

### Task 7: Wire the column into the table

**Files:**
- Modify: `frontend/src/lib/registry/index.ts:13`
- Modify: `frontend/src/lib/components/ResourceList.svelte:592-632`
- Test: `frontend/src/lib/__tests__/ResourceList.svelte.test.ts`

- [ ] **Step 1: Extend the RenderType union**

```ts
export type RenderType = "text" | "badge" | "age" | "progress" | "controlledBy" | "containers";
```

- [ ] **Step 2: Add the render branch**

In `frontend/src/lib/components/ResourceList.svelte`, import at the top of the
`<script>` alongside the other component imports:

```ts
  import ContainerSquares from "./ContainerSquares.svelte";
```

Then insert a branch in the `cell` snippet, directly before
`{:else if col.renderType === 'badge'}` (line 622). It ignores `value` — that
exists only as the sort key:

```svelte
      {:else if col.renderType === 'containers'}
        <ContainerSquares obj={item} ctxName={contextName} {gvr} />
```

- [ ] **Step 3: Verify types and the whole suite**

Run: `cd frontend && pnpm check && pnpm test`
Expected: no type errors; all tests pass.

If `gvr` is not already a prop of `ResourceList.svelte`, use the existing prop
that carries it — check the `$props()` destructure at the top of the file and
pass that identifier instead.

- [ ] **Step 4: Commit**

```bash
git add frontend/src/lib/registry/index.ts frontend/src/lib/components/ResourceList.svelte
git commit -m "feat(frontend): render the Containers column in the pod list"
```

---

### Task 8: Persisted column prefs must not hide the new column

`columns.svelte.ts:53-57` builds `visibleNames` by filtering the saved
`prefs.order`. Every existing user has a saved order that predates this column,
so they would never see it.

**The subtlety:** `prefs.order` *is* the visible set — unchecking a column in the
picker removes it from `order`. So "absent from order" means either "user hid it"
or "it did not exist yet", and the two cannot be told apart. Naively splicing in
every missing column would resurrect columns users deliberately hid.

The fix is to record what the descriptor offered at save time. `prefs.columns`
cannot serve: `#buildPrefs()` (line 166) only writes entries for columns with a
defined width, so it is a partial set.

**Files:**
- Modify: `internal/config/config.go:58-63`
- Modify: `frontend/src/api/github.com/Vilsol/klados/internal/config/models.js:342`
- Modify: `frontend/src/lib/stores/columns.svelte.ts:51-57` and `:162-171`
- Test: `frontend/src/lib/__tests__/columns.svelte.test.ts`

- [ ] **Step 1: Write the failing tests**

First **update the existing** `"merges saved prefs with descriptor"` test — it
asserts the old behaviour and must now declare that the user knew about `Age`
and hid it:

```ts
  it("merges saved prefs with descriptor", async () => {
    mockGetColumnPrefs.mockResolvedValue({
      order: ["Status", "Name"],
      columns: {Name: {width: 250}, Status: {width: 120}},
      sort: null,
      knownColumns: ["Name", "Namespace", "Status", "Age"],
    });

    await columnStore.loadForGVR("core.v1.pods");

    expect(columnStore.visibleColumns.map((c) => c.name)).toEqual(["Status", "Name"]);
    expect(columnStore.visibleColumns.find((c) => c.name === "Name")?.width).toBe(250);
    expect(columnStore.visibleColumns.find((c) => c.name === "Status")?.width).toBe(120);
  });
```

Then add:

```ts
  it("splices in descriptor columns added after prefs were saved", async () => {
    mockGetColumnPrefs.mockResolvedValue({
      order: ["Name", "Status"],
      columns: {},
      sort: null,
      knownColumns: ["Name", "Namespace", "Status"], // saved before "Age" existed
    });

    await columnStore.loadForGVR("core.v1.pods");

    expect(columnStore.visibleColumns.map((c) => c.name)).toEqual(["Name", "Status", "Age"]);
  });

  it("keeps user-hidden columns hidden", async () => {
    mockGetColumnPrefs.mockResolvedValue({
      order: ["Name", "Status"],
      columns: {},
      sort: null,
      knownColumns: ["Name", "Namespace", "Status", "Age"], // user unchecked Age
    });

    await columnStore.loadForGVR("core.v1.pods");

    expect(columnStore.visibleColumns.map((c) => c.name)).toEqual(["Name", "Status"]);
  });

  it("does not splice in columns hidden by the descriptor", async () => {
    mockGetColumnPrefs.mockResolvedValue({
      order: ["Name"], columns: {}, sort: null, knownColumns: ["Name"],
    });

    await columnStore.loadForGVR("core.v1.pods");

    expect(columnStore.visibleColumns.map((c) => c.name)).not.toContain("Namespace");
  });

  it("persists the descriptor's column names as knownColumns", async () => {
    mockGetColumnPrefs.mockResolvedValue(null);

    await columnStore.loadForGVR("core.v1.pods");
    columnStore.toggleColumn("Namespace");

    const saved = mockSetColumnPrefs.mock.calls.at(-1)?.[1];
    expect(saved.knownColumns).toEqual(["Name", "Namespace", "Status", "Age"]);
  });
```

If `toggleColumn` is not the method name on `columnStore`, use whichever public
mutator the file already exposes for showing/hiding a column — the point is only
to trigger a save.

- [ ] **Step 2: Run and confirm red**

Run: `cd frontend && npx vitest run src/lib/__tests__/columns.svelte.test.ts`
Expected: FAIL — `Age` missing, and `knownColumns` undefined on the saved prefs.

- [ ] **Step 3: Add the Go field**

In `internal/config/config.go`:

```go
type GVRColumnPrefs struct {
	Columns map[string]ColumnSettings `json:"columns"`
	Order   []string                  `json:"order"`
	Sort    *SortPrefs                `json:"sort,omitempty"`
	Pinned  []string                  `json:"pinned,omitempty"`
	// KnownColumns is every column the descriptor offered when these prefs were
	// saved. It lets the client tell "the user hid this" from "this did not
	// exist yet", so newly added columns can appear without resurrecting ones
	// the user deliberately removed.
	KnownColumns []string `json:"knownColumns,omitempty"`
}
```

- [ ] **Step 4: Add the field to the TS model**

In `frontend/src/api/github.com/Vilsol/klados/internal/config/models.js`, inside
the `GVRColumnPrefs` constructor (class at line 342), following the shape of the
existing `order` block:

```js
        if (!("knownColumns" in $$source)) {
            /**
             * @member
             * @type {string[]}
             */
            this["knownColumns"] = [];
        }
```

- [ ] **Step 5: Implement the merge and persist the set**

Replace lines 51-57 of `frontend/src/lib/stores/columns.svelte.ts`:

```ts
    // Determine visible order
    let visibleNames: string[];
    if (prefs?.order && prefs.order.length > 0) {
      visibleNames = prefs.order.filter((name) => poolMap.has(name));
      // A column absent from `order` was either hidden by the user or did not
      // exist when these prefs were saved. `knownColumns` tells them apart:
      // anything the saved prefs never knew about is new, so splice it in after
      // its nearest preceding descriptor neighbour. Prefs written before
      // knownColumns existed know nothing, so every default-visible column is
      // restored once — after which the set is persisted and this settles.
      const known = new Set(prefs.knownColumns ?? []);
      for (const [i, c] of pool.entries()) {
        if (known.has(c.name) || c.hidden || visibleNames.includes(c.name)) continue;
        const prev = pool.slice(0, i).reverse().find((p) => visibleNames.includes(p.name));
        const at = prev ? visibleNames.indexOf(prev.name) + 1 : 0;
        visibleNames.splice(at, 0, c.name);
      }
    } else {
      visibleNames = pool.filter((c) => !c.hidden).map((c) => c.name);
    }
```

And in `#buildPrefs()` (line 163), add to the `GVRColumnPrefs` constructor object:

```ts
      knownColumns: this.allColumns.map(({col}) => col.name),
```

- [ ] **Step 6: Run, confirm green, commit**

Run: `cd frontend && npx vitest run src/lib/__tests__/columns.svelte.test.ts && go test ./internal/config/`
Expected: PASS.

```bash
git add internal/config/config.go frontend/src/api/github.com/Vilsol/klados/internal/config/models.js frontend/src/lib/stores/columns.svelte.ts frontend/src/lib/__tests__/columns.svelte.test.ts
git commit -m "fix(columns): show newly added descriptor columns without unhiding user-hidden ones"
```

---

### Task 9: Auto-fit must not collapse the column

`autoFit()` measures `cell.scrollWidth`. Our cell clips its content with
`overflow: hidden`, so the measurement reports the clipped width and
double-clicking the resize handle shrinks the column instead of fitting it.
Task 5 already publishes `data-autofit-width`; this teaches `autoFit` to use it.

The measurement is extracted into a plain module so it can be tested directly.
Driving it through a rendered `DataTable` would not work: TanStack Virtual
renders no rows in jsdom (zero container height), so there would be no cells to
measure and the test would pass or fail for the wrong reason.

**Files:**
- Create: `frontend/src/lib/components/autofit.ts`
- Modify: `frontend/src/lib/components/DataTable.svelte:235-243`
- Test: `frontend/src/lib/__tests__/autofit.test.ts`

- [ ] **Step 1: Write the failing test**

Create `frontend/src/lib/__tests__/autofit.test.ts`:

```ts
import {describe, it, expect} from "vitest";
import {measureColumnWidth} from "$lib/components/autofit";

function cell(html: string): HTMLElement {
  const el = document.createElement("div");
  el.innerHTML = html;
  return el;
}

describe("measureColumnWidth", () => {
  it("returns the floor when there is nothing to measure", () => {
    expect(measureColumnWidth([])).toBe(60);
  });

  it("uses an explicit hint instead of the clipped scrollWidth", () => {
    // jsdom reports scrollWidth 0, which is exactly what a clipping cell does
    // in a real browser — the hint has to win.
    expect(measureColumnWidth([cell('<span data-autofit-width="120"></span>')])).toBe(120);
  });

  it("takes the widest hint across cells", () => {
    const cells = [
      cell('<span data-autofit-width="80"></span>'),
      cell('<span data-autofit-width="150"></span>'),
    ];
    expect(measureColumnWidth(cells)).toBe(150);
  });

  it("ignores a non-numeric hint and falls back to scrollWidth", () => {
    expect(measureColumnWidth([cell('<span data-autofit-width="wide"></span>')])).toBe(60);
  });
});
```

- [ ] **Step 2: Run and confirm red**

Run: `cd frontend && npx vitest run src/lib/__tests__/autofit.test.ts`
Expected: FAIL — module not found.

- [ ] **Step 3: Create the module**

Create `frontend/src/lib/components/autofit.ts`:

```ts
/**
 * Widest content width across a column's cells, floored at `floor`.
 *
 * Cells that clip their own content (the container squares) report a clipped
 * `scrollWidth`, which would shrink the column instead of fitting it. Such cells
 * publish their true width on a `data-autofit-width` descendant instead.
 */
export function measureColumnWidth(cells: Iterable<Element>, floor = 60): number {
  let max = floor;
  for (const cell of cells) {
    const el = cell as HTMLElement;
    const hint = Number(el.querySelector<HTMLElement>("[data-autofit-width]")?.dataset.autofitWidth);
    max = Math.max(max, Number.isFinite(hint) && hint > 0 ? hint : el.scrollWidth);
  }
  return max;
}
```

- [ ] **Step 4: Use it in DataTable**

Add to the imports in `frontend/src/lib/components/DataTable.svelte`:

```ts
  import {measureColumnWidth} from "./autofit";
```

Replace `autoFit` (lines 235-243):

```ts
  function autoFit(name: string) {
    const cells = scrollContainer?.querySelectorAll(`[data-col="${name}"]`);
    if (!cells) return;
    onresize?.(name, measureColumnWidth(cells));
  }
```

- [ ] **Step 5: Run, confirm green, commit**

Run: `cd frontend && npx vitest run src/lib/__tests__/autofit.test.ts && pnpm check`
Expected: PASS, no type errors.

```bash
git add frontend/src/lib/components/autofit.ts frontend/src/lib/components/DataTable.svelte frontend/src/lib/__tests__/autofit.test.ts
git commit -m "fix(table): honour autofit width hints from clipping cells"
```

---

### Task 10: Full verification

- [ ] **Step 1: Go**

Run: `go test ./internal/... -v`
Expected: PASS.

- [ ] **Step 2: Frontend**

Run: `cd frontend && pnpm check && pnpm test`
Expected: no type errors; all tests pass.

- [ ] **Step 3: Look at it**

Run: `task dev`, open a pod list against a real cluster, and check:

- Squares appear after `Ready`, one per container, init → main → ephemeral.
- Hover shows the three-line tooltip.
- Clicking a square opens a logs tab in the bottom panel for that container.
- Sorting by the column orders pods by container count.
- Dragging the column narrower compresses the gaps, then clips with a fade.
- Double-clicking the resize handle fits rather than collapses.

**Judge the dashed borders here.** The spec accepts a known risk that 1px dashed
on a 10px square is indistinguishable from solid, which would collapse
`blocked` / `failed` and flatten `unscheduled`. If it reads badly, the escape
hatches are in the spec's "Known risk" section — inline SVG with
`stroke-dasharray`, or moving the waiting distinction off the border channel.
Report what you see rather than fixing it silently; it is a design decision.

- [ ] **Step 4: Update TODO.md**

Remove the containers-column bullet (the first line) now that it is done.

```bash
git add TODO.md
git commit -m "docs: tick off the pod containers column"
```

---

## Notes for the implementer

- **Do not reuse `groupContainers()`** from `containers.ts`. It returns four
  buckets (splitting sidecars out of init), which breaks both the group order and
  the determinism requirement. Task 2 iterates the `spec` arrays directly.
- **Iterate `spec`, never `status`.** Kubelet sorts main container statuses
  alphabetically; status order is guaranteed to differ from the manifest.
- **The allowlist in Task 2 is deliberate.** Unknown waiting reasons must render
  as `blocked`. Do not convert it to a denylist of known-bad reasons.
- `frontend/src/lib/kubernetes/containers.ts` tests live at
  `frontend/src/lib/__tests__/containers.test.ts`, not in a `__tests__` folder
  beside the source.
- No proto change and no `buf generate` — descriptors ride as opaque JSON bytes
  and nothing validates `renderType` values.
