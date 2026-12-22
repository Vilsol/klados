import type {Field} from "./form.svelte";
import type {FormSources} from "./host";

/** What InputField gives the control it draws. */
export interface ControlProps {
  field: Field;
  /** The id of the element that takes the focus, which the label names. */
  id: string;
  labelId: string;
  describedby: string | undefined;
  invalid: boolean;
  /** A sensitive value that the user has not asked to see. */
  masked: boolean;
  sources: FormSources;
}

/** The attributes every control that holds the value carries. */
export function controlAttrs(p: Pick<ControlProps, "field" | "id" | "describedby" | "invalid">) {
  return {
    id: p.id,
    "aria-describedby": p.describedby,
    "aria-invalid": p.invalid || undefined,
    "aria-disabled": p.field.disabled || undefined,
    "aria-required": p.field.input.required || undefined,
  };
}
