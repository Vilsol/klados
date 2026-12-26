// A form's state (PLUGIN_UI.md 4.8.4): the user's drafts, what the host says
// about them, and the one way out to the host. The values are the user's: a
// new model changes what a field looks like and what is wrong with it, never
// what is in it.
import {untrack} from "svelte";
import {apart} from "$lib/utils/apart.svelte";
import type {Input, ReadOnly} from "../model";
import {type Draft, draftProblem, type Problem, toDraft, toValue} from "./draft";
import type {FormHost, FormRefusal, FormValues} from "./host";

/** How long the user must pause before typed text is sent. */
export const TYPING_MS = 300;

/** typing waits for a pause; now is for choices and toggles. */
export type EditKind = "typing" | "now";

/** What a form reads of a BlockForm or a Dialog (a flow gives the inputs of all its steps). */
export interface FormModel {
  inputs?: Input[];
  inputRev?: number;
  errors?: string[];
  readOnly?: ReadOnly;
}

const KNOWN: Record<Input["type"], true> = {
  text: true,
  textarea: true,
  number: true,
  quantity: true,
  duration: true,
  datetime: true,
  select: true,
  multiSelect: true,
  toggle: true,
  resourcePicker: true,
  namespacePicker: true,
  keyValue: true,
  stringList: true,
  code: true,
  file: true,
};

export class Field {
  readonly id: string;
  /** The latest resolved input; while the host works on it, the one before. */
  input = $state.raw() as Input;
  draft = $state.raw<Draft>("");
  /** The host has not resolved it (again) yet. */
  pending = $state(false);
  /** Why the host could not resolve it. */
  broken = $state<string>();
  /** The user has changed it. */
  edited = $state(false);
  #left = $state(false);
  #hostError = $state<string>();
  #seeded = false;
  /** What the user had put in, while the host has the field disabled. */
  #own: {draft: Draft} | undefined;
  #initial: unknown;
  readonly #form: FormState;
  readonly #local = $derived.by(() => (this.known && !this.broken ? draftProblem(this.input, this.draft) : undefined));

  constructor(form: FormState, input: Input) {
    this.#form = form;
    this.id = input.id;
    this.input = input;
    this.draft = toDraft(input, undefined);
  }

  get known(): boolean {
    return Object.hasOwn(KNOWN, this.input.type);
  }

  /** It has been resolved once: it has a value and can be drawn. */
  get resolved(): boolean {
    return this.#seeded;
  }

  get disabled(): boolean {
    return this.pending || this.broken !== undefined || this.input.disabled === true || this.formReadOnly;
  }

  get formReadOnly(): boolean {
    return this.#form.readOnly !== undefined;
  }

  get disabledReason(): string | undefined {
    return this.#form.readOnly?.reason ?? (this.input.disabled ? this.input.disabledReason : undefined);
  }

  /** What is wrong with the draft now, shown or not. */
  get problem(): Problem | undefined {
    if (this.pending) {
      return this.#seeded ? undefined : {message: "Still loading."};
    }
    if (this.disabled) {
      return this.#hostError ? {message: this.#hostError} : undefined;
    }
    return this.#local ?? (this.#hostError ? {message: this.#hostError} : undefined);
  }

  /** The problem to draw: once the user has left the field or tried to submit, or at once when a choice was taken away. */
  get shown(): Problem | undefined {
    const p = this.problem;
    return p && (this.#left || this.#form.attempted || p.gone) ? p : undefined;
  }

  /** What the user had put in, also while the host has the field disabled. */
  get mine(): Draft {
    return this.#own?.draft ?? this.draft;
  }

  /** The value for the host: what came, as it came, until the user changes it; null when the draft does not read. */
  get value(): unknown {
    return this.edited ? (toValue(this.input, this.mine) ?? null) : this.#initial;
  }

  /** The user changed the draft. Refused while disabled. */
  edit(draft: Draft, kind: EditKind): void {
    if (this.disabled) {
      return;
    }
    this.draft = draft;
    this.edited = true;
    this.#hostError = undefined;
    if (kind === "now") {
      this.#left = true;
    }
    this.#form.changed(this, kind);
  }

  /** The focus left the field. An untouched field does not complain. */
  left(): void {
    if (this.edited) {
      this.#left = true;
    }
  }

  /** The user wants to go on: its problem shows. */
  check(): void {
    this.#left = true;
  }

  /** @internal */
  apply(input: Input, judged: boolean): void {
    this.pending = input.state === "pending";
    this.broken =
      input.state && input.state !== "pending" && input.state !== "stale" ? (input.error ?? "This field could not be loaded.") : undefined;
    if ((this.pending || this.broken) && this.#seeded) {
      return;
    }
    this.input = input;
    if (this.pending || this.broken) {
      return;
    }
    if (!this.#seeded) {
      this.#seeded = true;
      this.draft = toDraft(input, input.value);
      this.#initial = input.value ?? (this.known ? (toValue(input, this.draft) ?? null) : null);
    }
    // A disabled field counts as its default, so that is what the user sees.
    if (input.disabled && !this.formReadOnly) {
      this.#own ??= {draft: this.draft};
      this.draft = toDraft(input, input.value);
    } else if (this.#own) {
      this.draft = this.#own.draft;
      this.#own = undefined;
    }
    if (judged) {
      this.#hostError = input.error;
    }
  }

  /** @internal */
  refuse(message: string): void {
    this.#hostError = message;
  }

  /** @internal */
  forget(): void {
    this.#initial = null;
    this.#own = undefined;
    this.draft = toDraft(this.input, undefined);
    this.#hostError = undefined;
  }
}

/** What the user had put into a field of a form that broke. */
interface Kept {
  id: string;
  type: Input["type"];
  draft: Draft;
}

export class FormState {
  readonly id: string | undefined;
  /** The inputs shown now, in order. */
  fields = $state.raw<Field[]>([]);
  readOnly = $state.raw<ReadOnly>();
  /** The user has tried to submit: every problem is shown. */
  attempted = $state(false);
  /** The host has answered the newest values. */
  settled = $state(true);
  /** How often the user changed something. */
  edits = $state(0);
  #hostErrors = $state.raw<string[]>([]);
  #refusal = $state.raw<string[]>([]);

  readonly #all = new Map<string, Field>();
  readonly #kept = new Map<string, Kept>();
  readonly #send: FormHost["send"];
  #rev: number;
  /** The fields changed since the last update, which its answer does not judge. */
  readonly #unsent = new Set<Field>();
  #waiting: ((answered: boolean) => void)[] = [];
  #timer: ReturnType<typeof setTimeout> | undefined;
  #closed = false;

  constructor(model: FormModel, opts: {id?: string; send?: FormHost["send"]; kept?: unknown} = {}) {
    this.id = opts.id;
    for (const k of (opts.kept as Kept[] | undefined) ?? []) {
      this.#kept.set(k.id, k);
    }
    this.#send = opts.send;
    // A form drawn again continues the server's count.
    this.#rev = model.inputRev ?? 0;
    this.apply(model);
  }

  /** Errors that belong to no field. */
  get errors(): string[] {
    return [...this.#refusal, ...this.#hostErrors];
  }

  get dirty(): boolean {
    // The fields shown are read so that a new one is noticed; hidden ones count too.
    return this.fields.length > 0 && [...this.#all.values()].some((f) => f.edited);
  }

  #savedAt = $state(-1);

  /** The user put something in since the last submit that went well. */
  get unsaved(): boolean {
    return this.dirty && this.edits !== this.#savedAt;
  }

  /** The submit went well. */
  saved(): void {
    this.attempted = false;
    this.#savedAt = this.edits;
  }

  /** Takes a new model, or returns false: one computed from older values than the last sent changes nothing but read-only. */
  apply(model: FormModel): boolean {
    return untrack(() => {
      this.readOnly = model.readOnly;
      if (this.#closed || (model.inputRev !== undefined && model.inputRev < this.#rev)) {
        return false;
      }
      this.settled = this.#unsent.size === 0;
      this.#hostErrors = model.errors ?? [];
      const fields = (model.inputs ?? []).map((input) => {
        let field = this.#all.get(input.id);
        if (!field || field.input.type !== input.type) {
          field = apart(() => new Field(this, input));
          this.#all.set(input.id, field);
        }
        field.apply(input, !this.#unsent.has(field));
        const kept = this.#kept.get(input.id);
        if (kept?.type === input.type && !field.disabled) {
          this.#kept.delete(input.id);
          field.edit(kept.draft, "typing");
        }
        return field;
      });
      if (fields.length !== this.fields.length || fields.some((f, i) => f !== this.fields[i])) {
        this.fields = fields;
      }
      if (this.settled) {
        this.#answered(true);
      }
      return true;
    });
  }

  #answered(answered: boolean): void {
    for (const done of this.#waiting.splice(0)) {
      done(answered);
    }
  }

  /** Waits until the host has answered the newest values; false when it will not. */
  answer(): Promise<boolean> {
    this.flush();
    if (this.settled || this.#closed || this.#unsent.size > 0) {
      return Promise.resolve(this.settled);
    }
    return new Promise((done) => this.#waiting.push(done));
  }

  /** @internal */
  changed(field: Field, kind: EditKind): void {
    this.#unsent.add(field);
    this.settled = false;
    this.edits++;
    clearTimeout(this.#timer);
    if (kind === "now") {
      this.flush();
    } else {
      this.#timer = setTimeout(() => this.flush(), TYPING_MS);
    }
  }

  /** Sends what the user changed since the last update, without waiting for a pause. */
  flush(): void {
    clearTimeout(this.#timer);
    if (this.#closed || this.#unsent.size === 0) {
      return;
    }
    if (this.#send) {
      try {
        this.#send({form: this.id, rev: this.#rev + 1, values: this.values()});
      } catch {
        // Too large for the transport. The answers to what was sent before
        // still count, and the submit checks everything.
        return;
      }
      this.#rev++;
    } else {
      this.settled = true;
    }
    this.#unsent.clear();
  }

  /** Sends the values again after the server lost them. A form that never sent any has nothing to say. */
  resend(): void {
    for (const f of this.#all.values()) {
      if (f.edited || this.#rev > 0) {
        this.#unsent.add(f);
      }
    }
    this.settled = this.#unsent.size === 0;
    this.flush();
  }

  /** What the user has put in, for a form that is made anew. */
  kept(): unknown {
    return [...this.#all.values()].filter((f) => f.edited).map((f): Kept => ({id: f.id, type: f.input.type, draft: f.mine}));
  }

  /** The same to copy it: Form.Text of internal/ui/panelview. */
  text(): string {
    return [...this.#all.values()]
      .filter((f) => f.edited)
      .map((f) => {
        const v = f.input.sensitive ? "(not copied)" : (f.value ?? f.mine);
        const text = typeof v === "string" ? v : JSON.stringify(v);
        return `${f.input.label || f.id}: ${text.includes("\n") ? "\n" : ""}${text}`.trim();
      })
      .join("\n");
  }

  /** The values of every field the form has shown. */
  values(): FormValues {
    return valuesOf([...this.#all.values()]);
  }

  /** The values to submit: only the fields shown now. */
  shownValues(): FormValues {
    return valuesOf(this.fields);
  }

  /** The fields the browser can tell are wrong; the host's own errors do not stop a submit, which asks it again. */
  invalid(fields: Field[] = this.fields): Field[] {
    return fields.filter((f) => (f.pending ? !f.resolved : !f.disabled && f.known && draftProblem(f.input, f.draft)));
  }

  /** The user wants to submit: shows every problem and returns the fields that stop it. */
  attempt(): Field[] {
    this.attempted = true;
    this.#refusal = [];
    return this.invalid();
  }

  /** The action failed: its field errors go to their fields until these change, the rest above the form. */
  refuse(r: FormRefusal): void {
    const rest = r.message ? [r.message] : [];
    this.attempted = true;
    for (const [id, message] of Object.entries(r.fieldErrors ?? {})) {
      const field = this.fields.find((f) => f.id === id);
      if (field) {
        field.refuse(message);
      } else {
        rest.push(message);
      }
    }
    this.#refusal = rest;
  }

  /** The form is gone: nothing more is sent and no value is kept. */
  close(): void {
    this.#closed = true;
    clearTimeout(this.#timer);
    this.#answered(false);
    for (const f of this.#all.values()) {
      f.forget();
    }
  }
}

function valuesOf(fields: Field[]): FormValues {
  return Object.fromEntries(fields.filter((f) => f.resolved).map((f) => [f.id, f.value]));
}
