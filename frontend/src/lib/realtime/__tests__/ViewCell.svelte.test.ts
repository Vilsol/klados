import {create, type MessageInitShape} from "@bufbuild/protobuf";
import {render} from "@testing-library/svelte";
import {describe, expect, it, vi} from "vitest";
import {type CellSchema, CellSchema as Schema, CellState} from "../../../gen/klados/v1/realtime_pb";
import {cellText, cellTimeMs, containersCell, controllerCell, healthCell} from "../cells";
import ViewCell from "../components/ViewCell.svelte";
import type {ViewColumn} from "../view-columns.svelte";

const cell = (init: MessageInitShape<typeof CellSchema>) => create(Schema, init);
const json = (v: unknown) => cell({v: {case: "json", value: new TextEncoder().encode(typeof v === "string" ? v : JSON.stringify(v))}});
const col = (over: Partial<ViewColumn>): ViewColumn => ({id: "X", name: "X", renderType: "text", align: "left", ...over});
const NOW = Date.parse("2026-11-29T12:00:00Z");

describe("cell readers", () => {
  it("read every kind and tolerate null and wrong kinds", () => {
    expect(cellText(undefined)).toBe("");
    expect(cellText(cell({}))).toBe("");
    expect(cellText(cell({v: {case: "i", value: 42n}}))).toBe("42");
    expect(cellText(cell({v: {case: "d", value: 0.5}}))).toBe("0.5");
    expect(cellText(cell({v: {case: "d", value: Number.NaN}}))).toBe("");
    expect(cellText(cell({v: {case: "b", value: false}}))).toBe("false");
    expect(cellText(cell({v: {case: "t", value: {seconds: 1n, nanos: 0}}}))).toBe("1970-01-01T00:00:01.000Z");
    expect(cellText(json({a: 1}))).toBe('{"a":1}');
    expect(cellText(json("{not json"))).toBe("");
    expect(cellText(cell({v: {case: "state", value: CellState.PENDING}}))).toBe("");

    expect(cellTimeMs(cell({v: {case: "s", value: "2026-11-29T11:00:00Z"}}))).toBe(NOW - 3_600_000);
    expect(cellTimeMs(cell({v: {case: "s", value: "yesterday"}}))).toBeUndefined();
    expect(cellTimeMs(cell({v: {case: "i", value: 5n}}))).toBeUndefined();

    expect(controllerCell(json({apiVersion: "apps/v1", kind: "ReplicaSet", name: "web-1"}))).toEqual({apiVersion: "apps/v1", kind: "ReplicaSet", name: "web-1"});
    expect(controllerCell(json({kind: 3, name: "x"}))).toBeUndefined();
    expect(controllerCell(json([1, 2]))).toBeUndefined();
    expect(controllerCell(cell({v: {case: "s", value: "ReplicaSet"}}))).toBeUndefined();

    expect(
      containersCell(
        json({containers: [{name: "app", state: "healthy", restarts: 2}, {name: "", state: "healthy"}, {name: "side", state: "exploded", group: "nope", restarts: "x"}, 7]}),
      ),
    ).toEqual({
      terminating: false,
      containers: [
        {name: "app", group: "main", state: "healthy", restarts: 2, message: ""},
        {name: "side", group: "main", state: "unscheduled", restarts: 0, message: ""},
      ],
    });
    expect(containersCell(json({containers: "nope"}))).toBeUndefined();
    expect(healthCell(json({level: "fine"}))).toBeUndefined();
  });
});

describe("ViewCell", () => {
  it("renders each cell state as a marker, never as a value", () => {
    for (const [state, text] of [
      [CellState.PENDING, "…"],
      [CellState.UNAVAILABLE, "—"],
      [CellState.ERROR, "!"],
    ] as const) {
      const {container, unmount} = render(ViewCell, {cell: cell({v: {case: "state", value: state}}), column: col({renderType: "age"}), now: NOW});
      expect(container.textContent?.trim()).toBe(text);
      expect(container.querySelector("[data-cell-state]")?.getAttribute("aria-label")).toBeTruthy();
      unmount();
    }
  });

  it("marks each cell state with a stable hook", () => {
    const hook = (state: CellState, details?: "loading" | "not-loaded") => {
      const {container, unmount} = render(ViewCell, {cell: cell({v: {case: "state", value: state}}), column: col({}), now: NOW, details});
      const el = container.querySelector("[data-cell-state]");
      const out = {hook: el?.getAttribute("data-cell-state"), text: container.textContent?.trim(), label: el?.getAttribute("aria-label")};
      unmount();
      return out;
    };
    expect(hook(CellState.PENDING)).toEqual({hook: "pending", text: "…", label: "Computing…"});
    expect(hook(CellState.UNAVAILABLE)).toEqual({hook: "unavailable", text: "—", label: "Not available"});
    expect(hook(CellState.ERROR)).toEqual({hook: "error", text: "!", label: "Evaluation failed"});
  });

  it("shimmers a pending cell while details load and says it is not loaded while they wait for demand", () => {
    const pending = cell({v: {case: "state", value: CellState.PENDING}});
    const loading = render(ViewCell, {cell: pending, column: col({renderType: "badge"}), now: NOW, details: "loading"});
    const shimmer = loading.container.querySelector('[data-cell-state="pending"]');
    expect(shimmer?.className).toContain("animate-pulse");
    expect(shimmer?.getAttribute("aria-label")).toBe("Loading details…");
    expect(loading.container.textContent?.trim()).toBe("");
    loading.unmount();

    const notLoaded = render(ViewCell, {cell: pending, column: col({}), now: NOW, details: "not-loaded"});
    const quiet = notLoaded.container.querySelector('[data-cell-state="not-loaded"]');
    expect(quiet?.getAttribute("title")).toBe("Details not loaded");
    expect(quiet?.className).not.toContain("animate-pulse");
    expect(notLoaded.container.textContent?.trim()).toBe("–");
    notLoaded.unmount();

    // Unavailable cells (a Helm release Secret's) and values render as they do without details.
    const unavailable = render(ViewCell, {cell: cell({v: {case: "state", value: CellState.UNAVAILABLE}}), column: col({}), now: NOW, details: "not-loaded"});
    expect(unavailable.container.querySelector('[data-cell-state="unavailable"]')?.textContent).toBe("—");
    unavailable.unmount();
    const value = render(ViewCell, {cell: cell({v: {case: "s", value: "Running"}}), column: col({}), now: NOW, details: "loading"});
    expect(value.container.textContent?.trim()).toBe("Running");
    expect(value.container.querySelector("[data-cell-state]")).toBeNull();
  });

  it("renders null, missing and oddly typed cells without throwing", () => {
    const cases: [ViewColumn, ReturnType<typeof cell> | undefined, string][] = [
      [col({renderType: "text"}), undefined, ""],
      [col({renderType: "text"}), cell({}), ""],
      [col({renderType: "age"}), cell({v: {case: "s", value: "2026-11-29T11:00:00Z"}}), "1h"],
      [col({renderType: "age"}), cell({v: {case: "t", value: {seconds: BigInt((NOW - 120_000) / 1000), nanos: 0}}}), "2m"],
      [col({renderType: "age"}), cell({v: {case: "b", value: true}}), "true"],
      [col({renderType: "badge"}), cell({v: {case: "i", value: 3n}}), "3"],
      [col({renderType: "controlledBy"}), cell({v: {case: "s", value: "Deployment"}}), ""],
      [col({renderType: "controlledBy"}), json(null), ""],
      [col({renderType: "containers"}), json({containers: null}), ""],
      [col({renderType: "containers"}), cell({v: {case: "d", value: 1.5}}), ""],
      [col({renderType: "progress"}), json([1, "a"]), '[1,"a"]'],
    ];
    for (const [column, c, text] of cases) {
      const {container, unmount} = render(ViewCell, {cell: c, column, now: NOW});
      expect(container.textContent?.trim()).toBe(text);
      unmount();
    }
  });

  it("renders the JSON cells that replace the containers and controlled-by renderers", async () => {
    const onowner = vi.fn();
    const onlogs = vi.fn();
    const owner = render(ViewCell, {
      cell: json({apiVersion: "apps/v1", kind: "ReplicaSet", name: "web-1"}),
      column: col({renderType: "controlledBy"}),
      now: NOW,
      onowner,
      ownerResolvable: () => true,
    });
    const btn = owner.getByRole("button", {name: "ReplicaSet"});
    expect(btn.getAttribute("title")).toBe("ReplicaSet/web-1");
    btn.click();
    expect(onowner).toHaveBeenCalledWith({apiVersion: "apps/v1", kind: "ReplicaSet", name: "web-1"});
    owner.unmount();

    const unresolvable = render(ViewCell, {cell: json({kind: "Thing", name: "t"}), column: col({renderType: "controlledBy"}), now: NOW, onowner, ownerResolvable: () => false});
    expect(unresolvable.queryByRole("button")).toBeNull();
    expect(unresolvable.container.textContent?.trim()).toBe("Thing");
    unresolvable.unmount();

    const pods = render(ViewCell, {
      cell: json({
        terminating: true,
        containers: [
          {name: "init", group: "init", state: "completed", restarts: 0},
          {name: "app", group: "main", state: "crashloop", restarts: 4, message: "CrashLoopBackOff (exit 1)"},
        ],
      }),
      column: col({renderType: "containers"}),
      now: NOW,
      onlogs,
    });
    const squares = pods.container.querySelectorAll("[data-container]");
    expect([...squares].map((s) => s.getAttribute("data-container"))).toEqual(["init", "app"]);
    expect(pods.container.querySelectorAll("[data-divider]")).toHaveLength(1);
    expect(squares[1]?.getAttribute("title")).toBe("app\nCrashLoopBackOff (exit 1) · restarted ×4");
    (squares[1] as HTMLButtonElement).click();
    expect(onlogs).toHaveBeenCalledWith("app");
  });

  it("shows the Name column's health input and the clickable namespace", () => {
    const onnamespace = vi.fn();
    const name = render(ViewCell, {cell: cell({v: {case: "s", value: "web"}}), column: col({id: "Name", name: "Name"}), now: NOW, health: json({level: "unhealthy", reason: "CrashLoopBackOff"})});
    expect(name.getByLabelText("CrashLoopBackOff")).toBeTruthy();
    name.unmount();
    const ns = render(ViewCell, {cell: cell({v: {case: "s", value: "prod"}}), column: col({id: "Namespace", name: "Namespace"}), now: NOW, onnamespace});
    ns.getByRole("button", {name: "prod"}).click();
    expect(onnamespace).toHaveBeenCalledWith("prod");
  });
});
