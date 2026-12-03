<script lang="ts">
  // The "type the name to confirm" field of a destructive confirmation.
  let {
    expected,
    value = $bindable(""),
    disabled = false,
  }: {
    expected: string;
    value?: string;
    disabled?: boolean;
  } = $props();

  const id = $props.id();
</script>

<div class="flex flex-col gap-1">
  <label for="typed-confirm-{id}" class="text-sm">
    Type <span class="font-mono font-semibold select-all">{expected}</span> to confirm
  </label>
  <input
    id="typed-confirm-{id}"
    type="text"
    bind:value
    {disabled}
    autocomplete="off"
    spellcheck="false"
    data-typed-confirm
    class="w-full text-sm font-mono bg-bg border border-border rounded px-3 py-1.5 focus:outline-none focus:ring-1 focus:ring-destructive"
  />
</div>
