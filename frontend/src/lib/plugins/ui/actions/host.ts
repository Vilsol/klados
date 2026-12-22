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

export interface RowObject {
  namespace?: string;
  name: string;
  uid: string;
}

/** What a rows table's bulk action is run for: a row's key, or a view table's object. */
export type BulkRow = RowObject | {k: string};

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
  confirmed?: boolean;
  /** What the user typed to confirm. */
  typed?: string;
}

/** What the user is asked: plugin, cluster and target are the host's words, the rest the template's. */
export interface ActionQuestion {
  plugin: string;
  cluster: string;
  target?: Ref;
  label: string;
  title: string;
  body?: string;
  confirmLabel?: string;
  typeToConfirm?: string;
  danger?: boolean;
}

/** What the frontend does now: a model's action, with what it does and nothing else. */
export type ActionPerform = Pick<Action, "kind" | "ref" | "in" | "navigate" | "text" | "url">;

/** What the server answers (PLUGIN_UI.md 4.10.5). */
export interface ActionAnswer {
  status: "ok" | "sent" | "confirm" | "refused" | "error" | "uncertain";
  refusal?: string;
  message?: string;
  confirmation?: ActionQuestion | null;
  perform?: ActionPerform | null;
  success?: {toast?: string; then?: ActionPerform} | null;
}

/** What a panel's actions need of the server; panelActions makes one from a PanelStore. */
export interface ActionHost {
  /** The state on screen, asked at the click; undefined while there is none. */
  shown: () => ShownPanel | undefined;
  /** RunAction. A rejection says nothing about what happened: the same request is sent again. */
  run: (request: ActionRequest) => Promise<ActionAnswer>;
}
