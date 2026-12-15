<script lang="ts">
  import ConfirmDialog from "$ui/ConfirmDialog.svelte";
  import {confirming, perform} from "./actions.svelte";
</script>

{#if confirming.action}
  {@const a = confirming.action}
  <ConfirmDialog
    bind:open={confirming.open}
    title={a.label}
    message={a.confirm}
    confirmLabel={a.label}
    onconfirm={() => perform(a)}
  />
{/if}
