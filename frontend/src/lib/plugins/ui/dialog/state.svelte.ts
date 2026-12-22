import {SvelteSet} from "svelte/reactivity";
import type {ActionAnswer} from "../actions/host";
import type {SubmitEnd} from "../actions/runner.svelte";
import {type Field, FormState} from "../inputs/form.svelte";
import type {FormHost, FormValues} from "../inputs/host";
import type {Action, Dialog} from "../model";

export type DialogStep = NonNullable<Dialog["steps"]>[number];

/**
 * An open dialog of a template (PLUGIN_UI.md 4.9): what was typed, the step
 * shown, and how its submit ended. All steps are one form, and which one is
 * shown is known only here. The model may come and go; this stays.
 */
export class DialogState {
  readonly form: FormState;
  /** The newest model that answers what was typed. */
  dialog = $state.raw<Dialog>();
  /** Next waits for the host's word on the step. */
  checking = $state(false);
  /** The submit was sent. */
  running = $state(false);
  /** The submit may have taken effect: what is known of it. */
  uncertain = $state<string>();
  #result = $state.raw<NonNullable<ActionAnswer["success"]>>();
  #at = $state<string>();
  /** Where the step stands, for one that is not there any more. */
  #was = 0;
  /** The steps that Next was asked for: their errors show. */
  readonly #tried = new SvelteSet<string>();
  /** The edits that the last submit had. */
  #sent = $state(0);
  #wait = 0;

  readonly steps = $derived(this.dialog?.steps ?? []);
  readonly #found = $derived(this.steps.findIndex((s) => s.id === this.#at));
  readonly index = $derived(this.#found >= 0 ? this.#found : Math.min(this.#was, Math.max(0, this.steps.length - 1)));
  readonly step: DialogStep | undefined = $derived(this.steps[this.index]);
  readonly last = $derived(this.index >= this.steps.length - 1);

  constructor(send?: FormHost["send"]) {
    this.form = new FormState({}, {send});
  }

  apply(dialog: Dialog): void {
    const {steps, inputs, inputRev, errors, readOnly} = dialog;
    if (this.form.apply({inputs: steps ? steps.flatMap((s) => s.inputs ?? []) : inputs, inputRev, errors, readOnly})) {
      this.dialog = dialog;
    }
  }

  /** Something would be lost with the dialog. */
  get dirty(): boolean {
    return this.form.dirty && this.form.edits !== this.#sent;
  }

  /** What a submit that keeps the dialog open came to, until something is changed. */
  get result(): NonNullable<ActionAnswer["success"]> | undefined {
    return this.dirty ? undefined : this.#result;
  }

  fieldsOf(step: DialogStep): Field[] {
    const ids = new Set(step.inputs?.map((i) => i.id));
    return this.form.fields.filter((f) => ids.has(f.id));
  }

  /** What is wrong with the step as a whole, or with a dialog that has none. */
  get errors(): string[] {
    const step = this.step;
    const own = step && (this.#tried.has(step.id) || this.form.attempted) ? (step.errors ?? []) : [];
    return [...this.form.errors, ...own];
  }

  #go(index: number): void {
    this.#was = index;
    this.#at = this.steps[index]?.id;
  }

  /** To the step before. What Next waits for does not count any more. */
  back(): void {
    this.stop();
    this.#go(Math.max(0, this.index - 1));
  }

  stop(): void {
    this.#wait++;
    this.checking = false;
  }

  /** To the next step, once the host has nothing against this one: true. */
  async next(): Promise<boolean> {
    const step = this.step;
    if (!step || this.checking) {
      return false;
    }
    for (const f of this.fieldsOf(step)) {
      f.check();
    }
    this.#tried.add(step.id);
    if (this.form.invalid(this.fieldsOf(step)).length > 0) {
      return false;
    }
    const wait = ++this.#wait;
    this.checking = true;
    const answered = await this.form.answer();
    if (wait !== this.#wait) {
      return false;
    }
    this.checking = false;
    const now = this.steps.find((s) => s.id === step.id);
    // Without an answer the submit checks it.
    if (answered && now && (this.fieldsOf(now).some((f) => f.problem) || now.errors?.length)) {
      return false;
    }
    this.#go(now ? this.steps.indexOf(now) + 1 : this.index);
    return true;
  }

  /** Sends all steps. True when it was done; else what is wrong shows, at the step that has it. */
  async submit(action: Action, run: (action: Action, values: FormValues) => Promise<SubmitEnd>): Promise<boolean> {
    if (this.running) {
      return false;
    }
    this.uncertain = undefined;
    this.#result = undefined;
    if (this.form.attempt().length > 0) {
      this.#toProblem();
      return false;
    }
    this.running = true;
    const edits = this.form.edits;
    try {
      const {done, refusal, uncertain} = await run(action, this.form.shownValues());
      this.uncertain = uncertain;
      if (refusal) {
        this.form.refuse(refusal);
        this.#toProblem();
      } else {
        this.form.attempted = false;
      }
      if (done) {
        this.#sent = edits;
        this.#result = done;
      }
      return done !== undefined;
    } finally {
      this.running = false;
    }
  }

  #toProblem(): void {
    const i = this.steps.findIndex((s) => this.fieldsOf(s).some((f) => f.shown) || s.errors?.length);
    if (i >= 0) {
      this.#go(i);
    }
  }

  close(): void {
    this.stop();
    this.form.close();
  }
}
