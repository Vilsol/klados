import type {Action, Ref, ValueSecret} from "../model";

/** One state of a panel: what it was opened with, and the revision and target of the PanelState on screen. */
export interface ShownPanel {
  pluginName: string;
  slot: string;
  templateId: string;
  /** Context id. */
  context: string;
  revision: bigint;
  targetUid?: string;
}

interface ObjectId {
  namespace?: string;
  name: string;
  uid: string;
}

export interface RowObject extends ObjectId {
  /** The row's version in the window, as the user saw it. */
  version: bigint;
}

/** What a rows table's bulk action is run for: a row's key, or a view table's object. */
export type BulkRow = ObjectId | {k: string};

/** One click. It says what was clicked, never what that does; the same request again is the same click. */
export interface ActionRequest {
  invocation: string;
  panel: ShownPanel;
  /** The action's k, which also names the row of a rows table. */
  action: string;
  /** For an action of a view table's rows. */
  row?: RowObject;
  /** For a bulk action: the server refuses those until the protocol has its field 5. */
  rows?: BulkRow[];
  /** The form's values. */
  input?: Record<string, unknown>;
  /** The user's yes to one question, and what they typed. It is good for that question only. */
  agreed?: {question: string; typed: string};
  /** Reverts the click of that invocation instead; only this one's own id and agreed count besides. */
  undoes?: string;
}

/** What the host knows will happen. The dialog draws all of it, apart from the plugin's words. */
export interface QuestionFacts {
  plugin: string;
  cluster: string;
  target?: Ref;
  /** The kind of the action that happens to it, and all of it in the host's words. */
  kind?: string;
  effect: string;
  /** The object does not exist yet. */
  creates?: boolean;
  /** How many objects, when more than one. */
  count?: number;
  danger?: boolean;
}

/** What the user is asked: facts are the host's, the rest are the template's words. */
export interface ActionQuestion {
  /** Names the question; the yes carries it back. */
  id: string;
  facts: QuestionFacts;
  label: string;
  title: string;
  body?: string;
  confirmLabel?: string;
  typeToConfirm?: string;
  /** ActionHost.preview tells what would change: at once, as the template wants it, or when the user asks. */
  preview?: "show" | "offer";
}

/** What an action would change (PLUGIN_UI.md 4.10.6), or why nobody can tell. */
export interface ActionPreview {
  outcome: "checked" | "refused" | "unchecked";
  why?: string;
  /** To an object that exists; none: nothing changes. */
  changes?: {path: string; op: "add" | "remove" | "change"; before?: string; after?: string; hidden?: boolean}[];
  more?: number;
  /** YAML of an object that would be made. */
  object?: string;
  cut?: boolean;
}

/** What the frontend does now: a model's action, with what it does and nothing else. */
export type ActionPerform = Pick<Action, "kind" | "ref" | "in" | "navigate" | "text" | "url" | "dialog" | "params" | "panel" | "target" | "container" | "port">;

/** What the server answers (PLUGIN_UI.md 4.10.5). */
export interface ActionAnswer {
  /** running: it goes on as an operation, which the app shows (stores/operations). */
  status: "ok" | "sent" | "confirm" | "refused" | "error" | "uncertain" | "running";
  refusal?: string;
  message?: string;
  /** What is wrong with a form's values, by input id. */
  fieldErrors?: Record<string, string> | null;
  question?: ActionQuestion;
  perform?: ActionPerform | null;
  success?: {toast?: string; then?: ActionPerform; close?: boolean; stay?: boolean} | null;
  /** For how long it can be reverted. */
  undoSeconds?: number;
}

/** What a panel's actions need of the server; panelActions makes one from a PanelStore. */
export interface ActionHost {
  /** The state on screen, asked at the click; undefined while there is none. */
  shown: () => ShownPanel | undefined;
  /**
   * RunAction. Without agreed the host runs nothing that needs a question; it
   * answers "confirm" with the question, and with another one when what was
   * agreed to is no longer so. A rejection says nothing about what happened: the same
   * request is sent again.
   */
  run: (request: ActionRequest) => Promise<ActionAnswer>;
  /** What the request, with the question it agrees to, would change. Rejects with the reason when nobody can tell. */
  preview?: (request: ActionRequest) => Promise<ActionPreview>;
  /** The base64 of a Secret's value that the state on screen offers to reveal. */
  secret?: (secret: ValueSecret, copy: boolean) => Promise<string>;
  /** The whole text of code block k of the state on screen. Rejects when that state is gone; the next one has it. */
  text?: (k: string) => Promise<string>;
}
