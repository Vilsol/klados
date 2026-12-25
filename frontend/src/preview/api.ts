import {fromJson, type JsonValue, toJson} from "@bufbuild/protobuf";
import {CellSchema, type ViewQuery, ViewQuerySchema} from "../gen/klados/v1/realtime_pb";
import type {ClusterFixture} from "$lib/plugins/ui/host/__tests__/cluster";
import type {ScriptRow} from "$lib/realtime/__tests__/scripted-view";
import type {Action, PanelModel} from "$lib/plugins/ui/model";
import type {FormUpdate} from "$lib/plugins/ui/inputs/host";
import type {Answer, YamlHelper} from "$lib/yaml/ask";

// What `klados plugin preview` answers (internal/plugin/author/server.go).

export interface Problem {
  file: string;
  line: number;
  column: number;
  message: string;
  fix?: string;
  severity: "error" | "warning";
}

export interface Shown {
  template: string;
  slot: string;
  label?: string;
  /** The kinds that it is for. */
  gvrs?: string[];
  subjects: string[];
}

export interface About {
  revision: number;
  name: string;
  version: string;
  problems: Problem[];
  templates: Shown[];
  states: string[];
  error?: string;
}

export interface Look {
  template: string;
  subject: string;
  state?: string;
  dialog?: string;
  params?: Record<string, unknown>;
  tabs?: Record<string, string>;
  forms?: Record<string, Pick<FormUpdate, "rev" | "values">>;
  expanded?: Record<string, string[]>;
  input?: Record<string, unknown>;
}

export interface Seen {
  model?: PanelModel;
  now: string;
  /** The open tabs by the keys of their blocks, also those that a case has open. */
  tabs?: Record<string, string>;
  hidden?: boolean;
  message?: string;
  outline: string;
  failed: {file: string; line: number; column: number; expr: string; message: string}[];
}

/** An action and what it would do. */
export interface Would {
  key: string;
  label: string;
  kind: Action["kind"];
  row?: string;
  disabled?: string;
  target?: Action["target"];
  effect?: Record<string, unknown>;
  onSuccess?: Record<string, unknown>;
  then?: Would;
  error?: string;
}

// The fixture cluster of the host blocks puts itself in the place of fetch.
const ask = globalThis.fetch.bind(globalThis);

async function call<T>(path: string, body?: unknown): Promise<T> {
  const answer = await ask(`/api/${path}`, body === undefined ? {} : {method: "POST", body: JSON.stringify(body)});
  const says = await answer.json();
  if (!answer.ok) {
    throw new Error(says.error);
  }
  return says;
}

export const about = () => call<About>("about");
export const look = (l: Look) => call<Seen>("look", l);
export const around = (l: Look) => call<ClusterFixture>("around", l);
export const would = (l: Look, key: string, uid = "", row = "") => call<Would>("action", {...l, key, uid, row});

export async function rows(l: Look, query: ViewQuery): Promise<ScriptRow[]> {
  const found = await call<{uid: string; name: string; namespace?: string; cells: JsonValue[]}[]>("rows", {
    ...l,
    query: toJson(ViewQuerySchema, query),
    ids: query.columnIds,
  });
  return found.map(({cells, ...row}) => ({
    ...row,
    cells: Object.fromEntries(cells.map((c, i) => [query.columnIds[i], fromJson(CellSchema, c)])),
  }));
}

/** The help with a code input. There is no cluster that has the schema of a kind. */
export const help = (schema: string | Record<string, unknown>): YamlHelper => ({
  ask: async (q) => (typeof schema === "string" ? undefined : call<Answer>("help", {...q, schema}).catch(() => undefined)),
});

/** Calls fn now and at each change of the plugin's files, until the returned function is called. */
export function onchange(fn: () => void): () => void {
  const changes = new EventSource("/api/changes");
  changes.onmessage = fn;
  return () => changes.close();
}
