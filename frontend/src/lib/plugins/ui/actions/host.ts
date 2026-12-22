import type {Action, Confirm} from "../model";

/** An object of a view table that a row or bulk action is run for. */
export interface RowObject {
  gvr: string;
  namespace: string;
  name: string;
  uid: string;
}

export interface ActionRow {
  /** rows and paged tables: the row's key. */
  k?: string;
  /** view tables: the row's object. */
  object?: RowObject;
}

export interface ActionRun {
  /** As the newest model has it. Its k names it in the panel, also among a rows table's rows. */
  action: Action;
  /** The row, for an action of a view table's rows and for a bulk action, which runs once per row. */
  row?: ActionRow;
  /** Bulk: how many rows the user chose, which the confirmation may name. */
  total?: number;
  /** The same for every call that one click causes. */
  invocation: string;
  /**
   * The user has confirmed. Without it the host must run nothing that has a
   * confirmation, and answer "confirm": the model cannot carry one that reads
   * a view's row or the number of rows.
   */
  confirmed: boolean;
  /** Undo what this token of an earlier result names, instead of running the action. */
  undo?: string;
}

export interface ActionResult {
  /**
   * PLUGIN_UI.md 4.10.3; "confirm" asks the user first and has done nothing.
   */
  status: "ok" | "error" | "refused" | "conflict" | "confirm";
  /** ok: onSuccess.toast, when the template has one. Else why. */
  message?: string;
  /** confirm: what to ask. */
  confirm?: Confirm;
  /** ok: a token that undoes it, offered for 10 seconds. */
  undo?: string;
  /** ok: onSuccess.navigate, resolved. */
  next?: Action;
}

/** What a confirmation with preview shows. */
export interface ActionPreview {
  /** A patch: each path that changes, as text. */
  changes?: {path: string; before?: string; after?: string}[];
  /** An apply: the object. */
  yaml?: string;
}

/**
 * What a panel's actions tell the server (RunAction, T15): the kinds that need
 * it, which are command, patch, apply, delete, download, refresh and
 * saveSettings. The rest is onaction's. The host checks everything again; what
 * the panel shows is not a permission.
 */
export interface ActionHost {
  /** Rejects only when no answer came, which says nothing about whether the action took effect. */
  run: (run: ActionRun) => Promise<ActionResult>;
  preview?: (run: ActionRun) => Promise<ActionPreview>;
  /** Evaluates the panel again after a conflict. */
  reload?: () => void;
}
