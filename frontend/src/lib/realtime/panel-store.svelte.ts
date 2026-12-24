// PanelStore: one plugin UI panel over the Session (docs/PLUGIN_UI.md 3.6 and
// 3.11): the resolved view model a renderer draws, and why there is none.
// The model is plugin-derived data. It is parsed as JSON and handed to the
// renderer as data; nothing here or in a renderer may treat a field of it as
// markup or code.

import {ErrorCode, type PanelState, PanelStatus, type SubError} from "../../gen/klados/v1/realtime_pb";
import type {PanelModel} from "../plugins/ui/model";
import {type ConnectionState, modelMajor, type PanelHandle, type PanelHostInit, type RealtimeClient} from "./client";

/** The model version this frontend's renderer draws (section 9). */
export const PANEL_MODEL_VERSION = "model/1.0";

export interface PanelTarget {
  plugin: string;
  /** The template's slot and id. */
  slot: string;
  templateId: string;
  /** Context id. */
  context: string;
  /** Per-object slots: the object; per-kind slots: only gvr. */
  object?: {gvr: string; namespace?: string; name?: string};
  /** Pages and dialogs: their params, sent as a JSON object. */
  params?: Record<string, unknown>;
  /** Elements and enum words the renderer lacks (section 9.2). */
  missing?: string[];
  /** What the window contributes; change it with setHost. */
  host?: PanelHostInit;
}

export type PanelPhase =
  /** No state yet on this Session. */
  | "connecting"
  | "reconnecting"
  | "loading"
  | "live"
  | "stale"
  /** The panel cannot be evaluated now; it recovers by itself. */
  | "error"
  /** The server refused or ended the panel; it does not reopen by itself. */
  | "failed"
  /** This server cannot show panels this window draws. */
  | "unavailable";

export interface PanelStoreStatus {
  phase: PanelPhase;
  message: string;
}

const decoder = new TextDecoder();
const encoder = new TextEncoder();

/** Parses model_json; throws unless it is an object naming its model version, slot and template. */
export function parsePanelModel(bytes: Uint8Array): PanelModel {
  const value: unknown = JSON.parse(decoder.decode(bytes));
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    throw new TypeError("the panel model is not an object");
  }
  const m = value as Record<string, unknown>;
  if (typeof m.model !== "string" || modelMajor(m.model) === undefined) {
    throw new TypeError("the panel model has no model version");
  }
  if (typeof m.slot !== "string" || typeof m.template !== "string") {
    throw new TypeError("the panel model has no slot or template");
  }
  return value as PanelModel;
}

export class PanelStore {
  connection = $state<ConnectionState>("connecting");
  /** The latest PanelState on this Session; undefined until the first. */
  state = $state.raw<PanelState | undefined>(undefined);
  /** The model of the latest state that had one; kept while there is none yet (a reconnect, a plugin loaded anew), so that a form keeps what was typed. */
  model = $state.raw<PanelModel | undefined>(undefined);
  /** The server refused or ended the panel. */
  error = $state.raw<SubError | undefined>(undefined);
  /** Why this server cannot show the panel; set instead of opening it. */
  unavailable = $state<string | undefined>(undefined);
  /** The latest model_json did not parse. */
  invalid = $state<string | undefined>(undefined);

  readonly #client: RealtimeClient;
  #handle: PanelHandle | undefined;
  #unsubscribeState: (() => void) | undefined;
  readonly #reopened = new Set<() => void>();
  /** What the last panel was of. */
  #of = "";

  constructor(client: RealtimeClient) {
    this.#client = client;
  }

  get status(): PanelStoreStatus {
    return panelStatus(this.connection, this.state, this.error, this.unavailable, this.invalid, this.model !== undefined);
  }

  open(target: PanelTarget): void {
    this.close();
    this.connection = this.#client.state;
    this.#unsubscribeState = this.#client.onState((s) => {
      this.connection = s;
    });
    this.state = undefined;
    this.model = undefined;
    this.error = undefined;
    this.unavailable = undefined;
    this.invalid = undefined;
    this.#handle = this.#client.openPanel(
      {
        plugin: target.plugin,
        slot: target.slot,
        templateId: target.templateId,
        context: target.context,
        target: target.object && {gvr: target.object.gvr, namespace: target.object.namespace ?? "", name: target.object.name ?? ""},
        paramsJson: target.params ? encoder.encode(JSON.stringify(target.params)) : new Uint8Array(),
        caps: {model: PANEL_MODEL_VERSION, missing: target.missing ?? []},
        host: target.host,
      },
      {
        reset: () => {
          this.state = undefined;
          this.unavailable = undefined;
        },
        opened: () => this.#tellReopened(),
        state: (s) => this.#apply(s),
        error: (e) => {
          this.#handle = undefined;
          this.error = e;
        },
        unavailable: (reason) => {
          this.unavailable = reason;
        },
      },
    );
    // The same one again, after an error or an outage: the server has nothing of
    // the one before. What was typed for another object is not for this one.
    const of = JSON.stringify([target.plugin, target.slot, target.templateId, target.context, target.object, target.params]);
    if (of === this.#of) {
      this.#tellReopened();
    }
    this.#of = of;
  }

  #tellReopened(): void {
    for (const fn of this.#reopened) {
      fn();
    }
  }

  /** The window's namespaces, locale or visibility changed; replaces all three. */
  setHost(host: PanelHostInit): void {
    this.#handle?.setHost(host);
  }

  /** What the user has put into a form; see PanelHandle.setInput. */
  setInput(form: string, rev: number, values: Record<string, unknown>): void {
    this.#handle?.setInput(form, rev, values);
  }

  closeInput(form: string): void {
    this.#handle?.closeInput(form);
  }

  /** Calls fn when the server has nothing of the forms any more: it was reached again, or the panel is a new one of the same. Returns the unregister function. */
  onReopened(fn: () => void): () => void {
    this.#reopened.add(fn);
    return () => this.#reopened.delete(fn);
  }

  close(): void {
    this.#handle?.close();
    this.#handle = undefined;
    this.#unsubscribeState?.();
    this.#unsubscribeState = undefined;
  }

  #apply(s: PanelState): void {
    this.state = s;
    this.unavailable = undefined;
    if (s.modelJson.length === 0) {
      if (s.status !== PanelStatus.LOADING) {
        this.model = undefined;
      }
      this.invalid = undefined;
      return;
    }
    try {
      this.model = parsePanelModel(s.modelJson);
      this.invalid = undefined;
    } catch (err) {
      this.model = undefined;
      this.invalid = err instanceof Error ? err.message : String(err);
      // biome-ignore lint/suspicious/noConsole: main.ts forwards console output to the server log
      console.error("realtime: panel model does not parse", err);
    }
  }
}

export function panelStatus(
  connection: ConnectionState,
  state: PanelState | undefined,
  error: SubError | undefined,
  unavailable: string | undefined,
  invalid: string | undefined,
  hasModel: boolean,
): PanelStoreStatus {
  if (error) {
    const message = error.code === ErrorCode.UNIMPLEMENTED ? "This klados cannot show plugin panels" : error.message || "The panel failed";
    return {phase: "failed", message};
  }
  if (unavailable !== undefined) {
    return {phase: "unavailable", message: unavailable};
  }
  if (connection === "failed" || connection === "closed") {
    return {phase: "failed", message: "The connection to the server was refused; reopen the window"};
  }
  if (connection === "reconnecting" || (connection === "connecting" && hasModel)) {
    return {phase: "reconnecting", message: "Showing the last known state until the connection is back"};
  }
  if (connection === "connecting" || !state) {
    return {phase: "connecting", message: ""};
  }
  if (invalid !== undefined) {
    return {phase: "error", message: `The panel sent a model this window cannot read: ${invalid}`};
  }
  switch (state.status) {
    case PanelStatus.LIVE:
      return {phase: "live", message: state.message};
    case PanelStatus.STALE:
      return {phase: "stale", message: state.message || "Updating"};
    case PanelStatus.ERROR:
      return {phase: "error", message: state.message || "The panel could not be evaluated"};
    default:
      return {phase: "loading", message: state.message};
  }
}
