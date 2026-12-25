import {create, type MessageInitShape} from "@bufbuild/protobuf";
import {render} from "@testing-library/svelte";
import {describe, expect, it} from "vitest";
import {type CellSchema, CellSchema as Schema, CellState} from "../../../gen/klados/v1/realtime_pb";
import BadgeValue from "$lib/plugins/ui/values/BadgeValue.svelte";
import {absoluteTime, relativeWords} from "$lib/plugins/ui/values/format";
import TimeValue from "$lib/plugins/ui/values/TimeValue.svelte";
import ViewCell from "../components/ViewCell.svelte";
import type {ViewColumn} from "../view-columns.svelte";

// The DOM of a representative set of list cells, pinned so a change to the
// shared value components cannot alter how lists draw without showing up here.
// An age's tooltip and accessible name are in the user's time zone and
// language, so they are pinned as placeholders.

const cell = (init: MessageInitShape<typeof CellSchema>) => create(Schema, init);
const str = (value: string) => cell({v: {case: "s", value}});
const json = (v: unknown) => cell({v: {case: "json", value: new TextEncoder().encode(JSON.stringify(v))}});
const col = (over: Partial<ViewColumn>): ViewColumn => ({id: "X", name: "X", renderType: "text", align: "left", ...over});
const NOW = Date.parse("2026-11-29T12:00:00Z");

type Case = [name: string, props: Record<string, unknown>];

const CASES: Case[] = [
  ["text", {cell: str("nginx:1.27"), column: col({})}],
  ["text empty", {cell: undefined, column: col({})}],
  ["text int", {cell: cell({v: {case: "i", value: 42n}}), column: col({})}],
  ["badge running", {cell: str("Running"), column: col({renderType: "badge"})}],
  ["badge true", {cell: str("True"), column: col({renderType: "badge"})}],
  ["badge crashloop", {cell: str("CrashLoopBackOff"), column: col({renderType: "badge"})}],
  ["badge pending", {cell: str("Pending"), column: col({renderType: "badge"})}],
  ["badge other", {cell: str("BestEffort"), column: col({renderType: "badge"})}],
  ["badge empty", {cell: str(""), column: col({renderType: "badge"})}],
  ["badge int", {cell: cell({v: {case: "i", value: 3n}}), column: col({renderType: "badge"})}],
  ["age seconds", {cell: str("2026-11-29T11:59:30Z"), column: col({renderType: "age"})}],
  ["age hours", {cell: str("2026-11-29T09:00:00Z"), column: col({renderType: "age"})}],
  ["age days", {cell: cell({v: {case: "t", value: {seconds: BigInt((NOW - 5 * 86_400_000) / 1000), nanos: 0}}}), column: col({renderType: "age"})}],
  ["age future skew", {cell: str("2026-11-29T12:00:05Z"), column: col({renderType: "age"})}],
  ["age not a time", {cell: cell({v: {case: "b", value: true}}), column: col({renderType: "age"})}],
  ["age empty", {cell: undefined, column: col({renderType: "age"})}],
  ["progress", {cell: cell({v: {case: "d", value: 0.5}}), column: col({renderType: "progress"})}],
  ["state pending", {cell: cell({v: {case: "state", value: CellState.PENDING}}), column: col({renderType: "badge"})}],
  ["state error", {cell: cell({v: {case: "state", value: CellState.ERROR}}), column: col({renderType: "age"})}],
  ["state unavailable", {cell: cell({v: {case: "state", value: CellState.UNAVAILABLE}}), column: col({})}],
  ["details loading", {cell: cell({v: {case: "state", value: CellState.PENDING}}), column: col({renderType: "badge"}), details: "loading"}],
  ["details not loaded", {cell: cell({v: {case: "state", value: CellState.PENDING}}), column: col({renderType: "age"}), details: "not-loaded"}],
  ["name with health", {cell: str("web-0"), column: col({id: "Name", name: "Name"}), health: json({level: "unhealthy", reason: "CrashLoopBackOff"})}],
  ["name plain", {cell: str("web-0"), column: col({id: "Name", name: "Name"})}],
  ["namespace", {cell: str("prod"), column: col({id: "Namespace", name: "Namespace"}), onnamespace: () => {}}],
  ["controlledBy", {cell: json({apiVersion: "apps/v1", kind: "ReplicaSet", name: "web-1"}), column: col({renderType: "controlledBy"}), onowner: () => {}}],
  [
    "containers",
    {
      cell: json({containers: [{name: "app", group: "main", state: "healthy", restarts: 1}]}),
      column: col({renderType: "containers"}),
    },
  ],
];

function localeFree(container: HTMLElement): string {
  let html = container.innerHTML;
  for (const time of container.querySelectorAll("time")) {
    const at = time.getAttribute("datetime") ?? "";
    html = html
      .replace(`title="${absoluteTime(at)}"`, 'title="{absoluteTime}"')
      .replace(`aria-label="${relativeWords(at, NOW)}"`, 'aria-label="{relativeWords}"');
  }
  return html;
}

describe("ViewCell DOM", () => {
  for (const [name, props] of CASES) {
    it(name, () => {
      const {container, unmount} = render(ViewCell, {now: NOW, ...props} as never);
      expect(localeFree(container)).toMatchSnapshot();
      unmount();
    });
  }
});

// ViewCell inlines these two rather than mounting a component per cell; the
// plugin UI values must draw exactly the same element.
describe("ViewCell and the plugin UI values draw the same element", () => {
  const element = (c: HTMLElement) => c.querySelector("span, time")?.outerHTML;

  it("badge", () => {
    for (const [text, tone] of [["Running", "info"], ["Failed", "error"], ["Pending", "neutral"], ["BestEffort", undefined], ["ImagePullBackOff", "error"], ["Init:CrashLoopBackOff", "error"], ["NotReady", "error"], ["Stalled", "error"], ["Cordoned", "warn"]] as const) {
      const list = render(ViewCell, {cell: str(text), column: col({renderType: "badge"}), now: NOW});
      const value = render(BadgeValue, {value: {t: "badge", text, tone, tooltip: text}});
      expect(element(list.container)).toBe(element(value.container));
      list.unmount();
      value.unmount();
    }
  });

  it("age", () => {
    for (const at of ["2026-11-29T11:59:30.000Z", "2026-11-24T12:00:00.000Z", "2026-11-29T12:00:05.000Z"]) {
      const list = render(ViewCell, {cell: str(at), column: col({renderType: "age"}), now: NOW});
      const value = render(TimeValue, {value: {t: "time", at}, now: NOW, table: true});
      expect(element(list.container)).toBe(element(value.container));
      list.unmount();
      value.unmount();
    }
  });
});
