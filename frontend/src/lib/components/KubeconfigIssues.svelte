<script lang="ts">
  import {TriangleAlert} from "lucide-svelte";
  import {ApplyParkedState, DiscardParkedState} from "$api/github.com/Vilsol/klados/internal/services/clusterservice.js";
  import {clusterStore, type KubeconfigIssues, type ParkedContext} from "$lib/stores/cluster.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {serverMessage} from "$lib/utils/errors";

  let {issues}: {issues: KubeconfigIssues} = $props();

  let root = $state<HTMLElement>();
  const parked = $derived(issues.parked ?? []);
  const count = $derived(issues.errors.length + parked.length);
  // Per parked name: the context "Apply to" puts it on, and whether Discard
  // was clicked once (the second click discards).
  let target = $state<Record<string, string>>({});
  let confirming = $state<string | null>(null);
  let busy = $state(false);

  $effect(() => {
    if (!clusterStore.issuesOpen) {
      return;
    }
    const close = (e: MouseEvent) => {
      if (!root?.contains(e.target as Node)) {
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

  async function act(name: string, run: () => Promise<unknown>, failure: string) {
    busy = true;
    try {
      await run();
      confirming = null;
      await clusterStore.loadKubeconfigIssues();
    } catch (e) {
      notificationStore.error(failure, serverMessage(e));
    } finally {
      busy = false;
    }
  }

  function apply(p: ParkedContext) {
    const id = target[p.name] ?? p.contexts[0]?.id;
    if (id) {
      void act(p.name, () => ApplyParkedState(p.name, id), `Failed to apply the settings kept for ${p.name}`);
    }
  }

  function discard(p: ParkedContext) {
    if (confirming !== p.name) {
      confirming = p.name;
      return;
    }
    void act(p.name, () => DiscardParkedState(p.name), `Failed to discard the settings kept for ${p.name}`);
  }
</script>

{#if count > 0}
  <div class="relative" bind:this={root}>
    <button
      type="button"
      onclick={() => clusterStore.issuesOpen = !clusterStore.issuesOpen}
      aria-expanded={clusterStore.issuesOpen}
      class="flex items-center gap-1 px-2 py-0.5 text-xs rounded border border-yellow-500/30 bg-yellow-500/10 text-yellow-500 hover:bg-yellow-500/20 transition-colors"
    >
      <TriangleAlert size={12} />
      {count} kubeconfig {count === 1 ? "problem" : "problems"}
    </button>
    {#if clusterStore.issuesOpen}
      <div class="absolute left-0 top-full mt-1 z-30 w-[480px] max-w-[90vw] max-h-96 overflow-auto bg-surface border border-border rounded shadow-lg p-3 text-xs space-y-3">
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
              <section class="space-y-1" aria-label={`Settings kept for ${p.name}`}>
                <div class="font-medium text-fg">
                  {p.name}
                  {#if p.readOnly}
                    <span class="ml-1 px-1 rounded bg-destructive/10 text-destructive">every context named {p.name} is read-only</span>
                  {/if}
                </div>
                <div class="text-muted">{p.reason} They apply to no context.</div>
                <div class="text-muted">Kept: {kept(p)}.</div>
                <div class="flex flex-wrap items-center gap-2 pt-1">
                  {#if p.contexts.length > 0}
                    <label class="flex items-center gap-1 text-muted">
                      Apply to
                      <select
                        class="bg-bg border border-border rounded px-1 py-0.5 text-fg"
                        value={target[p.name] ?? p.contexts[0].id}
                        onchange={(e) => target[p.name] = (e.target as HTMLSelectElement).value}
                      >
                        {#each p.contexts as c (c.id)}
                          <option value={c.id}>{c.displayName}</option>
                        {/each}
                      </select>
                    </label>
                    <button type="button" disabled={busy} onclick={() => apply(p)} class="px-2 py-0.5 rounded border border-border text-fg hover:bg-surface-hover disabled:opacity-50">Apply</button>
                  {/if}
                  <button type="button" disabled={busy} onclick={() => discard(p)} class="px-2 py-0.5 rounded border border-destructive/40 text-destructive hover:bg-destructive/10 disabled:opacity-50">
                    {confirming === p.name ? "Discard for good" : "Discard"}
                  </button>
                </div>
                {#if p.contexts.length > 0}
                  <div class="text-muted">Apply fills only what that context has not set itself; saved port-forwards stay off.</div>
                {/if}
              </section>
            {/each}
          </div>
        {/if}
      </div>
    {/if}
  </div>
{/if}
