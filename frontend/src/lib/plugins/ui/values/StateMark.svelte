<script lang="ts">
  import type {State} from "../model";

  // What a value draws instead of itself (PLUGIN_UI.md 4.2). stale is not
  // here: a stale value still draws, with a marker (Value.svelte).
  let {state, error, empty}: {state: Exclude<State, "stale">; error?: string; empty?: string} = $props();
</script>

{#if state === "pending"}
  <span
    class="inline-block align-middle h-3 w-12 max-w-full rounded bg-surface-hover motion-safe:animate-pulse"
    role="img"
    aria-label="Loading"
    aria-busy="true"
    data-value-state="pending"
  ></span>
{:else if state === "error"}
  <span class="text-xs font-semibold text-destructive" role="img" aria-label="Error" title={error || "Error"} data-value-state="error">!</span>
{:else if state === "unavailable"}
  <span class="text-muted" title={error || "Not available"} data-value-state="unavailable"
    ><span aria-hidden="true">—</span><span class="sr-only">Not available{error ? `: ${error}` : ""}</span></span
  >
{:else}
  <span class="text-muted" data-value-state="empty">{empty ?? "—"}</span>
{/if}
