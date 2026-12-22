<script lang="ts">
  import {type ControlProps, controlAttrs} from "./control";
  import type {DatetimeDraft} from "./draft";
  import {CONTROL, edge} from "./styles";

  // The platform's date and time controls. Shown in the user's time zone,
  // which is named; a dateOnly input is a date in UTC.
  let {field, id, labelId, describedby, invalid}: ControlProps = $props();
  const draft = $derived(field.draft as DatetimeDraft);
  const zone = $derived.by(() => {
    const at = new Date(`${draft.date || new Date().toISOString().slice(0, 10)}T${draft.time || "12:00"}`);
    const part = (timeZoneName: "short" | "longOffset") =>
      new Intl.DateTimeFormat(undefined, {timeZoneName})
        .formatToParts(Number.isNaN(at.getTime()) ? new Date() : at)
        .find((p) => p.type === "timeZoneName")?.value ?? "";
    const [name, offset] = [part("short"), part("longOffset")];
    return name === offset || name.startsWith("GMT") ? offset : `${name}, ${offset}`;
  });
  const attrs = $derived(controlAttrs({field, id, describedby, invalid}));
  const box = $derived(`${CONTROL} ${edge(invalid)} font-mono h-[34px]`);
  let date: HTMLInputElement | undefined = $state();
  let time: HTMLInputElement | undefined = $state();

  function read(e: Event) {
    // A half-typed date reads as "", which badInput tells from an empty one.
    const bad = date?.validity.badInput === true || time?.validity.badInput === true;
    const next = {date: date?.value ?? "", time: time?.value ?? "", bad};
    if (e.type === "input" || next.bad !== (draft.bad ?? false)) {
      field.edit(next, "typing");
    }
  }
</script>

<div
  class="flex flex-wrap items-center gap-2"
  role={field.input.dateOnly ? undefined : "group"}
  aria-labelledby={field.input.dateOnly ? undefined : labelId}
>
  <input
    {...attrs}
    bind:this={date}
    type="date"
    class="{box}"
    aria-label={field.input.dateOnly ? undefined : `${field.input.label}: date`}
    placeholder="YYYY-MM-DD"
    max="9999-12-31"
    readonly={field.disabled}
    value={draft.date}
    oninput={read}
    onkeyup={read}
    onblur={read}
  >
  {#if !field.input.dateOnly}
    <input
      {...attrs}
      id="{id}-time"
      bind:this={time}
      type="time"
      class="{box}"
      aria-label="{field.input.label}: time"
      placeholder="HH:MM"
      step={draft.time.length > 5 ? 1 : undefined}
      readonly={field.disabled}
      value={draft.time}
      oninput={read}
      onkeyup={read}
      onblur={read}
    >
    <span class="text-xs text-muted" title={Intl.DateTimeFormat().resolvedOptions().timeZone}>{zone}</span>
  {/if}
</div>
