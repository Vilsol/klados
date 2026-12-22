import type {Field} from "./form.svelte";

/** Focuses the control that is wrong, or the field's own. The browser scrolls to it. */
export function focusField(formId: string, field: Field): void {
  const id = `${formId}-${field.id}`;
  const at = field.shown?.at;
  const el = (at && document.getElementById(`${id}-${at}`)) || document.getElementById(id);
  el?.focus();
}

/** What a screen reader hears after a submit that did not go through. */
export function problemsText(errors: string[], fields: Field[]): string {
  const list = fields.map((f) => `${f.input.label}: ${f.shown?.message}`);
  const head = fields.length > 1 ? [`${fields.length} fields need attention.`] : [];
  return [...errors, ...head, ...list].join(" ");
}
