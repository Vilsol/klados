import {create, type MessageInitShape} from "@bufbuild/protobuf";
import {describe, expect, it} from "vitest";
import {CellSchema, CellState} from "../../../../../gen/klados/v1/realtime_pb";
import type {TableColumn} from "../../model";
import {columnValue} from "../column-cell";

type Spec = NonNullable<TableColumn["cell"]>;
type Cells = Record<string, MessageInitShape<typeof CellSchema>["v"]>;

const json = (v: unknown) => ({case: "json" as const, value: new TextEncoder().encode(JSON.stringify(v))});
const s = (value: string) => ({case: "s" as const, value});
const i = (value: number) => ({case: "i" as const, value: BigInt(value)});
const d = (value: number) => ({case: "d" as const, value});

/** The value of a column whose parts are cells named like them. */
function value(t: Spec["t"], main: string | undefined, cells: Cells, options: object = {}) {
  const spec = {t, main, parts: Object.fromEntries(Object.keys(cells).map((p) => [p, `cel:${p}`])), options: {empty: "—", ...options}} as unknown as Spec;
  return columnValue(spec, (id) => create(CellSchema, {v: cells[id.slice(4)]}));
}

describe("columnValue", () => {
  it("draws a badge with its tone and tooltip", () => {
    expect(value("badge", "badge", {badge: s("Ready"), tone: s("ok"), tooltip: s("fine")}, {variant: "pill"})).toEqual({
      t: "badge", tone: "ok", tooltip: "fine", text: "Ready", variant: "pill",
    });
    expect(value("badge", "badge", {badge: s("Ready"), tone: s("purple")})).not.toHaveProperty("tone");
  });

  it("knows the cell's states, the empty text, and a when that is false", () => {
    const state = (value: CellState) => ({case: "state" as const, value});
    expect(value("text", "text", {text: state(CellState.PENDING)})).toEqual({t: "text", state: "pending"});
    expect(value("text", "text", {text: state(CellState.ERROR)})).toMatchObject({state: "error"});
    expect(value("text", "text", {text: state(CellState.UNAVAILABLE)})).toMatchObject({state: "unavailable"});
    for (const v of [s(""), json([]), json(null), json({})]) {
      expect(value("text", "text", {text: v}, {empty: "none"})).toEqual({t: "text", state: "empty", empty: "none"});
    }
    expect(value("text", "text", {text: s("x"), when: {case: "b", value: false}})).toBeUndefined();
  });

  it("formats what the host leaves to the renderer", () => {
    expect(value("number", "number", {number: i(1250), unit: s("pods")})).toMatchObject({value: 1250, text: "1,250 pods"});
    expect(value("number", "number", {number: d(0.5)}, {format: "percent"})).toMatchObject({text: "50%"});
    expect(value("quantity", "quantity", {quantity: s("1536Mi")}, {unit: "auto", copy: true})).toMatchObject({text: "1.5 GiB", copy: "1.5 GiB"});
    expect(value("duration", "duration", {duration: s("1h30m5s")}, {precision: 2})).toMatchObject({seconds: 5405, text: "1h30m"});
    expect(value("duration", "since", {since: s("2026-12-20T10:00:00Z")})).toMatchObject({since: "2026-12-20T10:00:00.000Z"});
    expect(value("time", "time", {time: i(1_800_000_000), format: s("date")})).toMatchObject({at: "2027-01-15T08:00:00.000Z", format: "date"});
    expect(value("bool", "bool", {bool: {case: "b", value: false}}, {labels: ["On", "Off"]})).toMatchObject({value: false, text: "Off"});
  });

  it("fills bars from numbers and quantities", () => {
    expect(value("progress", "value", {value: i(3), max: i(4)})).toMatchObject({fraction: 0.75});
    expect(value("progress", "progress", {progress: d(1.7)})).toMatchObject({fraction: 1});
    expect(value("meter", "meter.value", {"meter.value": s("500m"), "meter.max": s("2")}, {unit: "cpu"})).toMatchObject({fraction: 0.25, label: "500m / 2 cores"});
    expect(
      value("meter", "meter.value", {"meter.value": i(3), "meter.min": i(1), "meter.max": i(5), "markers.0.at": i(4)}, {unit: "count", markers: [{label: "desired"}]}),
    ).toMatchObject({fraction: 0.5, label: "3 / 5", markers: [{at: 0.75, label: "desired"}]});
  });

  it("reads lists, maps and references, and cuts long ones", () => {
    expect(value("chips", "chips", {chips: json(["a", "b", {name: "web", kind: "Service"}])}, {max: 2})).toMatchObject({items: [{text: "a"}, {text: "b"}], more: 1});
    expect(value("labels", "labels", {labels: json({app: "web"})}, {gvr: "core.v1.pods", filterLink: true})).toMatchObject({items: [{key: "app", value: "web"}], gvr: "core.v1.pods"});
    expect(value("ref", "ref", {ref: json({kind: "Node", name: "n1"})})).toMatchObject({ref: {kind: "Node", name: "n1"}, text: "n1"});
    expect(value("link", "link", {link: s("javascript:alert(1)")})).toMatchObject({safe: false});
  });

  it("says so when a value is not of its type", () => {
    expect(value("number", "number", {number: s("many")})).toEqual({t: "number", state: "error", error: '"many" is not a number'});
    expect(value("quantity", "quantity", {quantity: s("1 Gi")})).toMatchObject({state: "error"});
    expect(value("ref", "ref", {ref: json({kind: "Node"})})).toMatchObject({state: "error"});
  });
});
