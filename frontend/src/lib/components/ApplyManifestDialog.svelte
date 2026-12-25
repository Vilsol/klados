<script lang="ts">
  import {BrowseManifestFile} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";
  import {ManifestText} from "$lib/manifest/text.svelte";
  import {capabilitiesStore} from "$lib/stores/capabilities.svelte.js";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import ManifestDialog from "./ManifestDialog.svelte";

  let {open = $bindable(), ctxName}: {open: boolean; ctxName: string} = $props();

  const text = new ManifestText();
  let manifestFileInput = $state<HTMLInputElement>();

  // Desktop: native open dialog (returns the file's content, like
  // pre-split). Web: hidden file input.
  async function openFile() {
    if (!capabilitiesStore.nativeDialogs) {
      manifestFileInput?.click();
      return;
    }
    try {
      const content = await BrowseManifestFile();
      if (content) {
        text.replace(content);
      }
    } catch (e: unknown) {
      notificationStore.push((e as {message?: string})?.message ?? "Could not open file", "error");
    }
  }

  async function onManifestFileChosen(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) {
      return;
    }
    try {
      const content = await file.text();
      if (content) {
        text.replace(content);
      }
    } catch (err: unknown) {
      notificationStore.push((err as {message?: string})?.message ?? "Could not open file", "error");
    } finally {
      input.value = "";
    }
  }

  // As in the native client (App.namespaceNow).
  const chosen = $derived(clusterStore.getSelectedNamespaces(ctxName));
  const namespace = $derived(chosen.length === 1 ? chosen[0] : "default");
</script>

<ManifestDialog bind:open {ctxName} title="Apply Manifest to" {namespace} {text}>
  {#snippet tools()}
    <input type="file" accept=".yaml,.yml,application/yaml" class="hidden" bind:this={manifestFileInput} onchange={onManifestFileChosen}>
    <button type="button" onclick={openFile} class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors">Open File…</button>
  {/snippet}
  {#snippet above()}
    <p class="px-4 py-2 border-b border-border shrink-0 text-xs text-muted">
      Objects without a namespace go to <span class="text-fg">{namespace}</span>. Nothing is sent before you have seen what would change.
    </p>
  {/snippet}
</ManifestDialog>
