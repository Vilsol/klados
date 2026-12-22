import type {Field} from "./form.svelte";

/** Focuses the control that is wrong, or the field's own. The browser scrolls to it. */
export function focusField(formId: string, field: Field): void {
  const id = `${formId}-${field.id}`;
  const at = field.shown?.at;
  const el = (at && document.getElementById(`${id}-${at}`)) || document.getElementById(id);
  el?.focus();
}

/** An attachment: Ctrl+Enter submits form from anywhere in the node, also where Enter alone means something else. */
export function submitKey(form: () => HTMLFormElement | undefined): (node: HTMLElement) => () => void {
  return (node) => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && !e.isComposing) {
        e.preventDefault();
        // The app has the same key for its own dialogs.
        e.stopPropagation();
        form()?.requestSubmit();
      }
    };
    node.addEventListener("keydown", onKey, true);
    return () => node.removeEventListener("keydown", onKey, true);
  };
}

/** What a screen reader hears after a submit that did not go through. */
export function problemsText(errors: string[], fields: Field[]): string {
  const list = fields.map((f) => `${f.input.label}: ${f.shown?.message}`);
  const head = fields.length > 1 ? [`${fields.length} fields need attention.`] : [];
  return [...errors, ...head, ...list].join(" ");
}
