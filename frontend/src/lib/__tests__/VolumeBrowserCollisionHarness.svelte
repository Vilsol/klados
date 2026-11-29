<script lang="ts">
  import VolumeBrowserCollisionDialog from "$lib/components/VolumeBrowserCollisionDialog.svelte";
  import {volumeBrowserStore} from "$lib/stores/volumeBrowser.svelte";
</script>

{#if volumeBrowserStore.collision}
  {@const c = volumeBrowserStore.collision}
  <VolumeBrowserCollisionDialog
    open={true}
    existingPodName={c.existingPodName}
    pvcName={c.pvcName}
    onattach={() => c.resolve('attach')}
    onreplace={() => c.resolve('replace')}
    oncancel={() => c.resolve('cancel')}
  />
{/if}
