// Whatever a cluster has in the fields that the page reads, it draws them (the native client has
// TestStrangeObjects of internal/native/app). VITE_STRANGE=n does it with n sets of objects.
import {cleanup, fireEvent, render, screen} from "@testing-library/svelte";
import type {Component} from "svelte";
import {tick} from "svelte";
import {create} from "@bufbuild/protobuf";
import {afterEach, expect, it, vi} from "vitest";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  GetResource: vi.fn().mockResolvedValue({}),
  GetResourceRaw: vi.fn().mockImplementation(async () => raw),
  ListResources: vi.fn().mockResolvedValue([]),
  GetAllowedActions: vi.fn().mockResolvedValue({}),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({GetCapabilities: vi.fn().mockResolvedValue({}), LogFrontend: vi.fn().mockResolvedValue(undefined)}));
const events = vi.hoisted(() => ({items: [] as unknown[]}));
vi.mock("$lib/realtime/view-objects.svelte", () => ({
  ViewObjects: class {
    items = events.items;
    rows = [];
    total = events.items.length;
    loaded = true;
    listStatus = {phase: "live", label: "", message: "", blocking: false};
    open() {}
    close() {}
  },
}));
vi.mock("uplot", () => ({
  default: class {
    data = [[]];
    series = [];
    setData() {}
    setSize() {}
    setSeries() {}
    setScale() {}
    destroy() {}
  },
}));
vi.mock("uplot/dist/uPlot.min.css", () => ({}));

import {CellState} from "../../gen/klados/v1/realtime_pb";
import {CellSchema} from "../../gen/klados/v1/realtime_pb";
import EventDetailPanel from "$lib/components/events/EventDetailPanel.svelte";
import ResourceDetail from "$lib/components/ResourceDetail.svelte";
import AggregateLogsPanel from "$lib/components/panels/AggregateLogsPanel.svelte";
import DriftPanel from "$lib/components/panels/DriftPanel.svelte";
import LogsPanel from "$lib/components/panels/LogsPanel.svelte";
import MetadataPanel from "$lib/components/panels/MetadataPanel.svelte";
import TerminalPanel from "$lib/components/panels/TerminalPanel.svelte";
import MetricsChart from "$lib/components/charts/MetricsChart.svelte";
import Sparkline from "$lib/components/charts/Sparkline.svelte";
import ViewCell from "$lib/realtime/components/ViewCell.svelte";
import LiveYamlEditor from "$lib/realtime/components/detail/LiveYamlEditor.svelte";
import LiveRelatedPanel from "$lib/realtime/components/detail/LiveRelatedPanel.svelte";
import LiveEventsPanel from "$lib/realtime/components/detail/LiveEventsPanel.svelte";
import LiveDetailHarness from "./stubs/LiveDetailHarness.svelte";

const odd: unknown[] = [
  null, "", "x", " ", "9999-99-99T99:99:99Z", "0000-00-00T00:00:00Z", "-1Ki", "1e999", "100%", "\0\x1b[31m\u202e\u200d\u{10ffff}", "long ".repeat(500), "a\nb\tc",
  0, -1, 1.5, Number.MAX_SAFE_INTEGER, -Number.MAX_VALUE, true, false,
  [], [null], [1, "a", [], {}], {}, {"": null}, {name: 1, type: [], status: {}}, [{name: "app"}, {name: "app"}],
];

let seed = 1;
function rnd(n: number): number {
  seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
  return Math.floor((seed / 2 ** 32) * n);
}
let changed = 0;
/** v with some of what is in it replaced. What finds an object stays. */
function strange(v: unknown, path = ""): unknown {
  if (path && !/^\.(metadata(\.(name|namespace|uid|resourceVersion))?|apiVersion|kind)$/.test(path) && rnd(8) === 0) {
    changed++;
    return structuredClone(odd[rnd(odd.length)]);
  }
  if (Array.isArray(v)) {
    return v.map((i) => strange(i, `${path}[]`));
  }
  return v && typeof v === "object" ? Object.fromEntries(Object.entries(v).map(([k, i]) => [k, strange(i, `${path}.${k}`)])) : v;
}

const at = "2026-01-01T00:00:00Z";
const pod = {
  apiVersion: "v1",
  kind: "Pod",
  metadata: {
    name: "web-1", namespace: "shop", uid: "u", resourceVersion: "1", creationTimestamp: at,
    labels: {app: "web", tier: "front"}, annotations: {"kubectl.kubernetes.io/last-applied-configuration": '{"kind":"Pod"}', note: "x"},
    ownerReferences: [{apiVersion: "apps/v1", kind: "ReplicaSet", name: "web", uid: "r", controller: true}], finalizers: ["a/b", "a/c"], managedFields: [{manager: "m"}],
  },
  spec: {
    nodeName: "n", containers: [{name: "app", image: "i", ports: [{containerPort: 80, name: "http"}], resources: {limits: {cpu: "1"}, requests: {cpu: "100m", memory: "1Gi"}}}, {name: "side"}],
    initContainers: [{name: "init"}], ephemeralContainers: [{name: "debug"}],
  },
  status: {
    phase: "Running", message: "m", reason: "r", conditions: [{type: "PodScheduled", status: "False", reason: "Unschedulable", message: "no room"}],
    containerStatuses: [{name: "app", ready: true, restartCount: 1, state: {waiting: {reason: "CrashLoopBackOff", message: "m"}}}],
  },
};
let raw: unknown = pod;
const event = {
  apiVersion: "v1", kind: "Event", metadata: {name: "e", namespace: "shop", uid: "e", creationTimestamp: at}, type: "Warning", reason: "BackOff",
  message: "Created pod: web-1", count: 3, firstTimestamp: at, lastTimestamp: at, eventTime: at, series: {count: 2, lastObservedTime: at},
  involvedObject: {kind: "Pod", apiVersion: "v1", name: "web-1", namespace: "shop", uid: "u"}, related: {kind: "Node", name: "n"}, source: {component: "kubelet", host: "n"}, reportingController: "k",
};
const descriptor = {
  group: "", version: "v1", resource: "pods", kind: "Pod", gvr: "core.v1.pods", columns: [], overviewFields: [],
  detailPanels: ["yaml", "events", "logs", "terminal", "aggregate-logs", "metrics", "drift", "related"],
  actions: [{name: "scale", label: "Scale", type: "builtin"}, {name: "restart", label: "Restart", type: "builtin"}, {name: "delete", label: "Delete", type: "builtin"}, {name: "port-forward", label: "Forward", type: "builtin"}],
};
const id = {ctxName: "c", gvr: "core.v1.pods", namespace: "shop", name: "web-1"};
const now = Date.parse(at);

/** What failed while it was drawn. */
const failed: string[] = [];
async function draws(what: string, component: unknown, props: Record<string, unknown>, then?: () => Promise<void>) {
  const failing = (e: ErrorEvent) => {
    failed.push(`${what}: ${e.message}`);
    e.preventDefault();
  };
  window.addEventListener("error", failing);
  try {
    const {unmount} = render(component as Component<Record<string, unknown>>, props);
    await tick();
    await tick();
    await then?.();
    unmount();
  } catch (e) {
    failed.push(`${what}: ${String(e).split("\n")[0]}`);
    try {
      cleanup();
    } catch {
      // half of it is there
    }
  }
  window.removeEventListener("error", failing);
}

afterEach(() => cleanup());

const SETS = Number(import.meta.env.VITE_STRANGE ?? 10);

it("draws an object with strange fields", async () => {
  for (let i = 0; i < SETS; i++) {
    seed = i + 1;
    const obj = strange(pod) as Record<string, unknown>;
    raw = obj;
    await draws("detail", LiveDetailHarness, {component: ResourceDetail, childProps: {obj, descriptor, ...id}}, async () => {
      for (const tab of ["YAML", "Events", "Logs", "Terminal", "Aggregate Logs", "Metrics", "Related"]) {
        await fireEvent.click(screen.getByText(tab));
        await tick();
      }
    });
    await draws("logs", LogsPanel, {obj, ...id});
    await draws("terminal", TerminalPanel, {obj, ...id, tabKind: "terminal-pending", tabId: "t"});
    await draws("all logs", AggregateLogsPanel, {...id});
    await draws("metadata", MetadataPanel, {obj, ...id});
    await draws("changes", DriftPanel, {obj, ...id});
    await draws("related", LiveRelatedPanel, {obj, contextName: "c"});
    await draws("yaml", LiveYamlEditor, {obj, ...id});
  }
  expect(changed).toBeGreaterThan(SETS);
  expect([...new Set(failed)]).toEqual([]);
}, 120_000);

it("draws strange events", async () => {
  failed.length = 0;
  for (let i = 0; i < SETS; i++) {
    seed = i + 1;
    const e = strange(event) as typeof event;
    const more = strange({...event, metadata: {...event.metadata, uid: undefined}}) as typeof event;
    events.items = [e, more, more];
    for (const props of [{uid: "u"}, {uid: "u", compact: true, limit: 2, types: ["Warning"]}, {query: {}, limit: 2}]) {
      await draws("events", LiveEventsPanel, {ctxName: "c", namespace: "shop", client: {}, onopenresource: () => undefined, now, ...props});
    }
    await draws("event", EventDetailPanel, {
      seen: {severity: "Warning", reason: "r", kind: "Pod", name: "web-1", message: "m", count: 1, first: now, last: undefined, grouped: false},
      event: e, now,
    }, () => fireEvent.click(screen.getByText("YAML")).then(() => undefined));
  }
  expect([...new Set(failed)]).toEqual([]);
}, 120_000);

it("draws strange cells", async () => {
  failed.length = 0;
  const column = (renderType: string, columnId = "X") => ({id: columnId, name: columnId, renderType}) as never;
  const bytes = (v: unknown) => new TextEncoder().encode(JSON.stringify(v));
  const squares = {terminating: false, containers: [{name: "app", group: "main", state: "healthy", restarts: 0, message: ""}, {name: "app", group: "main", state: "x"}]};
  const values = [
    undefined,
    ...[...odd, squares, strange(squares)].map((v) => ({case: "json", value: bytes(v)})),
    ...odd.filter((v) => typeof v === "string").map((value) => ({case: "s", value})),
    ...[0, -1, Number.NaN, Number.POSITIVE_INFINITY, 1e300].map((value) => ({case: "d", value})),
    {case: "i", value: 2n ** 63n - 1n}, {case: "b", value: true}, {case: "state", value: CellState.ERROR}, {case: "state", value: 99}, {case: "json", value: new Uint8Array([123])},
    ...[0n, 253402300799n, -62135596800n, 10n ** 15n].map((seconds) => ({case: "t", value: {seconds, nanos: 0}})),
  ];
  for (const v of values) {
    const cell = v && create(CellSchema, {v} as never);
    for (const type of ["text", "badge", "age", "progress", "controlledBy", "containers", "plugin", "sparkline", "x"]) {
      await draws(type, ViewCell, {cell, column: column(type), now, health: cell, onnamespace: () => undefined, onowner: () => undefined, onlogs: () => undefined});
    }
    for (const name of ["Name", "Namespace"]) {
      await draws(name, ViewCell, {cell, column: column("text", name), now, health: cell, onnamespace: () => undefined});
    }
  }
  expect([...new Set(failed)]).toEqual([]);
}, 120_000);

it("draws strange numbers in charts", async () => {
  failed.length = 0;
  const numbers = [0, -1, 1e-300, 1e300, -Number.MAX_VALUE, Number.MAX_SAFE_INTEGER];
  const lines = [null, [], [{t: 0, v: 0}], numbers.map((v, i) => ({t: numbers[(i + 3) % numbers.length], v}))];
  for (const points of lines) {
    await draws("sparkline", Sparkline, {points: points ?? []});
    for (const unit of ["bytes", "cores", "ratio", "x"]) {
      for (const labels of [null, {}, {container: ""}]) {
        await draws("chart", MetricsChart, {title: "t", unit, series: [{labels, points}, {labels, points: lines[2]}], annotations: [{t: 0, label: "x", severity: "x"}], thresholds: [{label: "x", series: points}]});
      }
    }
  }
  expect([...new Set(failed)]).toEqual([]);
}, 120_000);
