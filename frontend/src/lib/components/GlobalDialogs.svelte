<script lang="ts">
  // The app-wide Apply Manifest, Create Resource and port-forward dialogs. Each acts on the
  // cluster its store pinned when it opened, never the active one.
  import CreateResourceDialog from "$lib/components/CreateResourceDialog.svelte";
  import ApplyManifestDialog from "$lib/components/ApplyManifestDialog.svelte";
  import PortForwardDialog from "$lib/components/PortForwardDialog.svelte";
  import {createResourceStore} from "$lib/stores/createResource.svelte";
  import {applyManifestStore} from "$lib/stores/applyManifest.svelte";
  import {portForwardDialogStore} from "$lib/stores/portForwardDialog.svelte";
</script>

<!-- Each begins anew when it is opened. -->
{#if createResourceStore.open}
  <CreateResourceDialog bind:open={createResourceStore.open} ctxName={createResourceStore.context} gvr={createResourceStore.gvr} />
{/if}
{#if applyManifestStore.open}
  <ApplyManifestDialog bind:open={applyManifestStore.open} ctxName={applyManifestStore.context} />
{/if}
{#if portForwardDialogStore.target}
  {@const to = portForwardDialogStore.target}
  {@const pod = to.gvr === "core.v1.pods"}
  <PortForwardDialog
    prefillContext={to.context}
    prefillNamespace={to.namespace}
    prefillTargetKind={pod ? "pod" : "selector"}
    prefillTarget={to.name}
    prefillGVR={pod ? "" : to.gvr}
    prefillRemotePort={to.port}
    onclose={() => (portForwardDialogStore.target = null)}
  />
{/if}
