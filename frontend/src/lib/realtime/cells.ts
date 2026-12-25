// Reading Cell values (proto/klados/v1/realtime.proto, Cell) for renderers.
// Every reader tolerates a missing cell, a null cell, a CellState and a value
// of an unexpected kind: the server owns the expressions, so the frontend
// cannot assume what a column evaluates to.

import {timestampMs} from "@bufbuild/protobuf/wkt";
import type {Cell} from "../../gen/klados/v1/realtime_pb";
import {CellState} from "../../gen/klados/v1/realtime_pb";
import type {SquareGroup, SquareState} from "../kubernetes/containers";

const decoder = new TextDecoder();
const jsonCache = new WeakMap<Uint8Array, unknown>();

/** The parsed JSON of a json cell; undefined for other kinds and for bytes that do not parse. */
export function cellJson(cell: Cell | undefined): unknown {
  if (cell?.v.case !== "json") {
    return ;
  }
  const bytes = cell.v.value;
  if (jsonCache.has(bytes)) {
    return jsonCache.get(bytes);
  }
  let value: unknown;
  try {
    value = JSON.parse(decoder.decode(bytes));
  } catch {
    value = undefined;
  }
  jsonCache.set(bytes, value);
  return value;
}

export function cellState(cell: Cell | undefined): CellState | undefined {
  return cell?.v.case === "state" ? cell.v.value : undefined;
}

/** "" for a time that no Date can hold. */
const iso = (ms: number): string => (Number.isNaN(new Date(ms).getTime()) ? "" : new Date(ms).toISOString());

export function cellText(cell: Cell | undefined): string {
  const v = cell?.v;
  switch (v?.case) {
    case "s":
      return v.value;
    case "i":
      return v.value.toString();
    case "d":
      return Number.isFinite(v.value) ? String(v.value) : "";
    case "b":
      return v.value ? "true" : "false";
    case "t":
      return iso(timestampMs(v.value));
    case "json": {
      const parsed = cellJson(cell);
      if (parsed === undefined || parsed === null) {
        return "";
      }
      return typeof parsed === "string" ? parsed : JSON.stringify(parsed);
    }
    default:
      return "";
  }
}

/**
 * The value an expression produced: numbers, strings, booleans, ISO strings
 * for timestamps, parsed JSON. Null and state cells are undefined.
 */
export function cellValue(cell: Cell | undefined): unknown {
  const v = cell?.v;
  switch (v?.case) {
    case "s":
    case "b":
    case "d":
      return v.value;
    case "i":
      return Number(v.value);
    case "t":
      return iso(timestampMs(v.value));
    case "json":
      return cellJson(cell);
    default:
      return ;
  }
}

/** Milliseconds since the epoch for timestamp cells and ISO strings (CEL over JSON yields strings). */
export function cellTimeMs(cell: Cell | undefined): number | undefined {
  const v = cell?.v;
  if (v?.case === "t") {
    return iso(timestampMs(v.value)) ? timestampMs(v.value) : undefined;
  }
  if (v?.case === "s" && v.value) {
    const ms = Date.parse(v.value);
    return Number.isNaN(ms) ? undefined : ms;
  }
  return ;
}

export interface ControllerCell {
  apiVersion: string;
  kind: string;
  name: string;
}

/** The controlledBy cell: the controller owner reference, `{apiVersion, kind, name}`. */
export function controllerCell(cell: Cell | undefined): ControllerCell | undefined {
  const v = cellJson(cell);
  if (!isObject(v) || typeof v.kind !== "string" || typeof v.name !== "string" || !v.kind || !v.name) {
    return ;
  }
  return {apiVersion: typeof v.apiVersion === "string" ? v.apiVersion : "", kind: v.kind, name: v.name};
}

export interface ContainerCellSquare {
  name: string;
  group: SquareGroup;
  state: SquareState;
  restarts: number;
  /** Free text for the tooltip ("running · ready", "CrashLoopBackOff (exit 1)"). */
  message: string;
}

export interface ContainersCell {
  terminating: boolean;
  containers: ContainerCellSquare[];
}

const SQUARE_STATES = new Set<string>(["unscheduled", "creating", "starting", "healthy", "crashloop", "failed", "completed", "blocked"]);
const SQUARE_GROUPS = new Set<string>(["init", "main", "ephemeral"]);

/**
 * The containers cell: `{terminating, containers: [{name, group, state, restarts, message}]}`,
 * with state already classified by the server. Entries without a name are dropped; an
 * unknown state renders as "unscheduled" (neutral), an unknown group as "main".
 */
export function containersCell(cell: Cell | undefined): ContainersCell | undefined {
  const v = cellJson(cell);
  if (!(isObject(v) && Array.isArray(v.containers))) {
    return ;
  }
  const containers: ContainerCellSquare[] = [];
  for (const c of v.containers) {
    if (!isObject(c) || typeof c.name !== "string" || !c.name) {
      continue;
    }
    const state = typeof c.state === "string" && SQUARE_STATES.has(c.state) ? (c.state as SquareState) : "unscheduled";
    const group = typeof c.group === "string" && SQUARE_GROUPS.has(c.group) ? (c.group as SquareGroup) : "main";
    const restarts = typeof c.restarts === "number" && Number.isFinite(c.restarts) ? Math.max(0, Math.floor(c.restarts)) : 0;
    containers.push({name: c.name, group, state, restarts, message: typeof c.message === "string" ? c.message : ""});
  }
  return {terminating: v.terminating === true, containers};
}

export type HealthLevel = "healthy" | "unhealthy" | "progressing";

/** The `Name:health` input: `{level, reason}`. */
export function healthCell(cell: Cell | undefined): {level: HealthLevel; reason: string} | undefined {
  const v = cellJson(cell);
  if (!isObject(v) || (v.level !== "healthy" && v.level !== "unhealthy" && v.level !== "progressing")) {
    return ;
  }
  return {level: v.level, reason: typeof v.reason === "string" ? v.reason : ""};
}

export function cellStateLabel(state: CellState): string {
  switch (state) {
    case CellState.PENDING:
      return "Computing…";
    case CellState.UNAVAILABLE:
      return "Not available";
    case CellState.ERROR:
      return "Evaluation failed";
    default:
      return "";
  }
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}
