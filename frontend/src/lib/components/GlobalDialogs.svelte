<script lang="ts">
  // The app-wide Apply Manifest and Create Resource dialogs. Each acts on the
  // cluster its store pinned when it opened, never the active one.
  import CreateResourceDialog from "$lib/components/CreateResourceDialog.svelte";
  import ApplyManifestDialog from "$lib/components/ApplyManifestDialog.svelte";
  import {createResourceStore} from "$lib/stores/createResource.svelte";
  import {applyManifestStore} from "$lib/stores/applyManifest.svelte";
</script>

<CreateResourceDialog
  bind:open={createResourceStore.open}
  ctxName={createResourceStore.context}
  gvr={createResourceStore.gvr}
  onsuccess={createResourceStore.onsuccess}
/>
<ApplyManifestDialog bind:open={applyManifestStore.open} ctxName={applyManifestStore.context} />
