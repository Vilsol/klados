import type {Action, Ref} from "../model";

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
}

/** What the host knows will happen. The dialog draws all of it, apart from the plugin's words. */
export interface QuestionFacts {
  plugin: string;
  cluster: string;
  target?: Ref;
  /** What happens to it, in the host's words. */
  effect: string;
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
}

/** What the frontend does now: a model's action, with what it does and nothing else. */
export type ActionPerform = Pick<Action, "kind" | "ref" | "in" | "navigate" | "text" | "url">;

/** What the server answers (PLUGIN_UI.md 4.10.5). */
export interface ActionAnswer {
  status: "ok" | "sent" | "confirm" | "refused" | "error" | "uncertain";
  refusal?: string;
  message?: string;
  /** What is wrong with a form's values, by input id. */
  fieldErrors?: Record<string, string> | null;
  question?: ActionQuestion;
  perform?: ActionPerform | null;
  success?: {toast?: string; then?: ActionPerform} | null;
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
}
