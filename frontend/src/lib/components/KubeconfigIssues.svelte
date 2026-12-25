<script lang="ts">
  import {TriangleAlert} from "lucide-svelte";
  import {ApplyParkedState, DeleteKubeconfigCopy, DiscardParkedState, PreviewParkedState} from "$api/github.com/Vilsol/klados/internal/services/clusterservice.js";
  import {clusterStore, type KubeconfigIssues, type MergeSummary, type ParkedContext} from "$lib/stores/cluster.svelte";
  import {visibleName} from "$lib/utils/visible";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {serverMessage} from "$lib/utils/errors";

  let {issues}: {issues: KubeconfigIssues} = $props();

  let root = $state<HTMLElement>();
  const parked = $derived(issues.parked ?? []);
  const merged = $derived(issues.merged ?? []);
  const left = $derived(issues.left ?? []);
  const count = $derived((issues.errors?.length ?? 0) + parked.length);
  // Per parked name: the context "Apply to" puts it on. An action first
  // shows what it will do (PreviewParkedState) and runs on confirmation.
  let target = $state<Record<string, string>>({});
  let confirming = $state<{name: string; into?: string; summary: MergeSummary} | null>(null);
  // The path of the copy that the user is asked about.
  let deleting = $state<string | null>(null);
  let busy = $state(false);

  $effect(() => {
    if (!clusterStore.issuesOpen) {
      return;
    }
    const close = (e: MouseEvent) => {
      // Not e.target: a button that is replaced when it is clicked has no parent any more.
      if (root && !e.composedPath().includes(root)) {
        clusterStore.issuesOpen = false;
      }
    };
    window.addEventListener("click", close);
    return () => window.removeEventListener("click", close);
  });

  function plural(n: number, one: string, many: string): string {
    return n === 1 ? one : `${n} ${many}`;
  }

  // What is kept, by kind and count, never by value.
  function kept(p: ParkedContext): string {
    const parts: string[] = [];
    const settings = p.settings.settings ?? [];
    if (settings.includes("readOnly")) {
      parts.push("read-only");
    }
    const other = settings.filter((s) => s !== "readOnly").length;
    if (other > 0) {
      parts.push(plural(other, "a cluster setting", "cluster settings"));
    }
    if (p.settings.prometheusUrl) {
      parts.push("a Prometheus URL");
    }
    if (p.settings.forwards) {
      parts.push(plural(p.settings.forwards, "a saved port-forward", "saved port-forwards"));
    }
    if (p.session.namespace) {
      parts.push("a namespace");
    }
    if (p.session.tabs) {
      parts.push(plural(p.session.tabs, "an open tab", "open tabs"));
    }
    if (p.settings.startupCluster) {
      parts.push("the startup cluster");
    }
    if (p.session.connected) {
      parts.push("a connection");
    }
    return parts.length ? parts.join(", ") : "nothing but the name";
  }

  async function act(run: () => Promise<unknown>, failure: string) {
    busy = true;
    try {
      await run();
      confirming = null;
      deleting = null;
      await clusterStore.loadKubeconfigIssues();
    } catch (e) {
      notificationStore.error(failure, serverMessage(e));
    } finally {
      busy = false;
    }
  }

  // chosen is the context "Apply to" picks: the user's choice, else the
  // one the settings were kept for while it is loaded, else the first.
  function chosen(p: ParkedContext): string {
    return target[p.name] ?? (p.targetLoaded ? p.target?.id : undefined) ?? p.contexts?.[0].id ?? "";
  }

  // ask shows what Apply (into set) or Discard would do.
  async function ask(p: ParkedContext, into?: string) {
    busy = true;
    try {
      confirming = {name: p.name, into, summary: await PreviewParkedState(p.name, into)};
    } catch (e) {
      notificationStore.error(`Failed to read the settings kept for ${p.name}`, serverMessage(e));
    } finally {
      busy = false;
    }
  }

  function confirm() {
    const c = confirming;
    if (!c) {
      return;
    }
    if (c.into) {
      const into = c.into;
      void act(() => ApplyParkedState(c.name, into), `Failed to apply the settings kept for ${c.name}`);
    } else {
      void act(() => DiscardParkedState(c.name), `Failed to discard the settings kept for ${c.name}`);
    }
  }
</script>

{#if count > 0 || left.length > 0 || merged.length > 0}
  <!-- In a narrow window the panel has the width of the toolbar. -->
  <div class="lg:relative" bind:this={root}>
    <button
      type="button"
      onclick={() => clusterStore.issuesOpen = !clusterStore.issuesOpen}
      aria-expanded={clusterStore.issuesOpen}
      class="flex items-center gap-1 px-2 py-0.5 text-xs rounded border border-yellow-500/30 bg-yellow-500/10 text-yellow-500 hover:bg-yellow-500/20 transition-colors"
    >
      <TriangleAlert size={12} />
      {#if count > 0}
        {count} kubeconfig {count === 1 ? "problem" : "problems"}
      {:else if left.length > 0}
        Unused kubeconfig copies
      {:else}
        Kept settings applied
      {/if}
    </button>
    {#if clusterStore.issuesOpen}
      <div class="absolute left-0 max-lg:inset-x-2 top-full mt-1 z-30 w-[480px] max-lg:w-auto max-h-96 overflow-auto bg-surface border border-border rounded shadow-lg p-3 text-xs space-y-3">
        {#each issues.errors as e (`${e.path}\0${e.context ?? ""}`)}
          <div>
            <div class="font-medium text-destructive break-all">{e.path}</div>
            <div class="text-muted">{e.context ? `Context "${e.context}": ` : ""}{e.error}</div>
          </div>
        {/each}
        {#if parked.length > 0}
          <div class="pt-2 border-t border-border space-y-3">
            <div class="font-medium text-fg">Settings kept from before context ids</div>
            {#each parked as p (p.name)}
              <section class="space-y-1" aria-label={`Settings kept for ${visibleName(p.name)}`}>
                <div class="font-medium text-fg">
                  {visibleName(p.name)}
                  {#if p.readOnly}
                    <span class="ml-1 px-1 rounded bg-destructive/10 text-destructive">every context named {visibleName(p.name)} is read-only</span>
                  {/if}
                </div>
                <div class="text-muted">{p.reason} They apply to no context.</div>
                <div class="text-muted">Kept: {kept(p)}.</div>
                {#if confirming?.name === p.name}
                  <div class="rounded border border-border bg-bg p-2 space-y-2" role="alertdialog" aria-label={`Confirm for ${p.name}`}>
                    <div class="text-fg">{confirming.summary.text}</div>
                    <div class="flex gap-2">
                      <button type="button" disabled={busy} onclick={confirm} class="px-2 py-0.5 rounded border border-border text-fg hover:bg-surface-hover disabled:opacity-50">
                        {confirming.into ? "Apply" : "Discard for good"}
                      </button>
                      <button type="button" disabled={busy} onclick={() => confirming = null} class="px-2 py-0.5 rounded border border-border text-muted hover:bg-surface-hover">Cancel</button>
                    </div>
                  </div>
                {:else}
                  <div class="flex flex-wrap items-center gap-2 pt-1">
                    {#if p.contexts?.length}
                      <label class="flex items-center gap-1 text-muted">
                        Apply to
                        <select
                          class="bg-bg border border-border rounded px-1 py-0.5 text-fg"
                          value={chosen(p)}
                          onchange={(e) => target[p.name] = (e.target as HTMLSelectElement).value}
                        >
                          {#each p.contexts as c (c.id)}
                            <option value={c.id}>{c.displayName}</option>
                          {/each}
                        </select>
                      </label>
                      <button type="button" disabled={busy} onclick={() => ask(p, chosen(p))} class="px-2 py-0.5 rounded border border-border text-fg hover:bg-surface-hover disabled:opacity-50">Apply…</button>
                    {/if}
                    <button type="button" disabled={busy} onclick={() => ask(p)} class="px-2 py-0.5 rounded border border-destructive/40 text-destructive hover:bg-destructive/10 disabled:opacity-50">Discard…</button>
                  </div>
                {/if}
              </section>
            {/each}
          </div>
        {/if}
        {#if left.length > 0}
          <div class="space-y-3 not-first:pt-2 not-first:border-t border-border">
            <div class="font-medium text-fg">Copies that klados does not use any more</div>
            <div class="text-muted">Klados made them when you imported a kubeconfig, and kept them when you forgot it. They have credentials.</div>
            {#each left as l (l.path)}
              <section class="space-y-1" aria-label={`Copy ${l.path}`}>
                <div class="font-medium text-fg break-all">{l.path}</div>
                {#if l.contexts?.length}
                  <div class="text-muted">Contexts: {l.contexts.join(", ")}</div>
                {/if}
                {#if deleting === l.path}
                  <div class="rounded border border-border bg-bg p-2 space-y-2" role="alertdialog" aria-label={`Confirm for ${l.path}`}>
                    <div class="text-fg">The copy is deleted for good, with its credentials. The file that you imported it from is not touched.</div>
                    <div class="flex gap-2">
                      <button type="button" disabled={busy} onclick={() => act(() => DeleteKubeconfigCopy(l.path), "Failed to delete the copy")} class="px-2 py-0.5 rounded border border-border text-fg hover:bg-surface-hover disabled:opacity-50">Delete for good</button>
                      <button type="button" disabled={busy} onclick={() => deleting = null} class="px-2 py-0.5 rounded border border-border text-muted hover:bg-surface-hover">Cancel</button>
                    </div>
                  </div>
                {:else}
                  <button type="button" disabled={busy} onclick={() => deleting = l.path} class="px-2 py-0.5 rounded border border-destructive/40 text-destructive hover:bg-destructive/10 disabled:opacity-50">Delete…</button>
                {/if}
              </section>
            {/each}
          </div>
        {/if}
        {#if merged.length > 0}
          <div class="pt-2 border-t border-border space-y-2">
            <div class="font-medium text-fg">Kept settings applied by themselves</div>
            {#each merged as m, i (i)}
              <div class="text-muted">{m.text}</div>
            {/each}
          </div>
        {/if}
      </div>
    {/if}
  </div>
{/if}
