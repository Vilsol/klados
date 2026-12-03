<script lang="ts">
  import {decodeSecret, describeBinary, hexPreview} from "$lib/utils/secret-value";

  let {b64}: {b64: string} = $props();

  const value = $derived(decodeSecret(b64));
</script>

{#if value.kind === "text" && value.text === ""}
  <span class="text-muted italic">(empty)</span>
{:else if value.kind === "text"}
  <pre class="whitespace-pre-wrap break-all">{value.text}</pre>
{:else if value.kind === "binary"}
  <div class="flex flex-col gap-0.5">
    <span class="text-muted">{describeBinary(value.bytes)}</span>
    <span>{hexPreview(value.bytes)}</span>
  </div>
{:else}
  <span class="text-muted">Not valid base64</span>
{/if}
