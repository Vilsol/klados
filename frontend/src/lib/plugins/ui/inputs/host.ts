import type {Action, Input} from "../model";
import type {YamlHelper} from "$lib/yaml/ask";
import type {FormState} from "./form.svelte";

/** A form's values for the host, by input id; null for an empty or unreadable number, quantity, duration, date, file or object. */
export type FormValues = Record<string, unknown>;

export interface FormUpdate {
  /** The form's id in the template; undefined for a dialog's own form. */
  form?: string;
  /** Higher than every earlier one. The model computed from these values carries it as inputRev. */
  rev: number;
  /** Every input the form has shown, also those hidden now: the host decides which count. */
  values: FormValues;
}

export interface FormSubmit {
  form?: string;
  action: Action;
  /** Only the inputs shown now. */
  values: FormValues;
}

/** A form for what is around it. */
export interface OpenForm {
  readonly state: FormState;
  /** Shows the problems there are, and goes to the first. */
  complain: () => Promise<void>;
  /** What its button does; whether it went well. */
  submit: () => Promise<boolean>;
}

/** The action's outcome, when it did not succeed (PLUGIN_UI.md 4.10.3). */
export interface FormRefusal {
  message?: string;
  fieldErrors?: Record<string, string>;
}

/**
 * What a form tells the host. Sensitive values are among the values: neither
 * side may log or store them.
 */
export interface FormHost {
  /**
   * The one way a form's values reach the server while it is open (T27:
   * UpdatePanelInput). Debounced by the form. The answer is a later model with
   * the update's rev as inputRev; a model with a lower one is ignored. May
   * throw when the values are too large to send; the form then goes on with
   * the browser's checks and the submit's.
   */
  send?: (update: FormUpdate) => void;
  /**
   * Registers resend, to be called when the server may have forgotten the
   * values (the panel was opened again after a reconnect). Returns the
   * unregister function.
   */
  onreopen?: (resend: () => void) => () => void;
  /** The form is not drawn any more: the server forgets what is sensitive. */
  closed?: (form?: string) => void;
  /** The form is drawn, for whoever is around it; returns what to do when it is no more. */
  opened?: (form: OpenForm) => () => void;
  /** Whoever is around the form has the button that submits it. */
  bare?: boolean;
  /** Runs the submit action (T15, T29). Nothing, or a refusal to show. */
  submit?: (s: FormSubmit) => Promise<FormRefusal | undefined>;
}

export interface PickItem {
  /** The value; unique in its list. */
  key: string;
  label: string;
  description?: string;
  /** The choice is held but no longer offered. */
  gone?: boolean;
}

/** A searchable list of any length, read by index: the rows on screen only. */
export interface PickSource {
  readonly total: number;
  at: (index: number) => PickItem | undefined;
  search: (text: string) => void;
  /** The rows on screen, for a source that loads them. */
  viewport?: (first: number, count: number) => void;
  /** Shown in place of rows: loading, or why there are none. */
  readonly status?: string;
  close?: () => void;
}

/** Cluster data the pickers read, given by the app (app-sources.svelte.ts) or a test. */
export interface FormSources {
  /** The cluster's namespaces; undefined while unknown or when the user may not list them. */
  namespaces?: () => string[] | undefined;
  /** Opens a resourcePicker's view. The keys are refKey of the object. */
  objects?: (view: Record<string, unknown>) => PickSource;
  /** The help with a code input whose schema is this one, or that of a GVR. */
  help?: (schema: string | Record<string, unknown>) => YamlHelper;
}

/** What Form.svelte takes besides its block; Block.svelte passes them down. */
export interface FormHandlers {
  host?: FormHost;
  sources?: FormSources;
}

export type InputType = Input["type"];
