<script lang="ts">
  // The watched Secret has its values blanked by the cache (redacted_fields):
  // only the keys are real. Revealing or copying a value reads the Secret once
  // with GetResource, on that click, and never through the watch.
  import {Check, Copy, Eye, EyeOff} from "lucide-svelte";
  import {SectionHeader, copyText} from "@klados/ui";
  import {GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import type {KubernetesResource} from "$lib/types";
  import {toggleSet} from "$lib/utils/collections";
  import {liveDetail} from "../../live-detail";

  let {obj}: {obj: Record<string, KubernetesResource>} = $props();

  const live = liveDetail();

  function isRecord(v: unknown): v is Record<string, unknown> {
    return typeof v === "object" && v !== null && !Array.isArray(v);
  }

  const secretType = $derived<string>(typeof obj.type === "string" ? obj.type : "Opaque");
  const keys = $derived(Object.keys(isRecord(obj.data) ? obj.data : {}));
  const revision = $derived<string>(`${obj.metadata?.uid ?? ""}/${obj.metadata?.resourceVersion ?? ""}`);

  let values = $state.raw<{revision: string; data: Record<string, string>} | undefined>(undefined);
  let pending: {revision: string; promise: Promise<Record<string, string> | undefined>} | undefined;
  let busy = $state<string | null>(null);
  let error = $state("");
  let revealed = $state<Set<string>>(new Set());
  let copied = $state<string | null>(null);

  // Values read for an older revision (or another Secret) are not shown.
  $effect(() => {
    if (values && values.revision !== revision) {
      values = undefined;
      revealed = new Set();
    }
  });

  async function read(rev: string): Promise<Record<string, string> | undefined> {
    const where = live?.where();
    const namespace: string = obj.metadata?.namespace ?? "";
    const name: string = obj.metadata?.name ?? "";
    if (!where) {
      throw new Error("no cluster to read from");
    }
    const res: unknown = await GetResource(where.context, where.gvr, namespace, name);
    const raw = isRecord(res) && isRecord(res.data) ? res.data : {};
    const data: Record<string, string> = {};
    for (const [k, v] of Object.entries(raw)) {
      if (typeof v === "string") {
        data[k] = v;
      }
    }
    if (rev === revision) {
      values = {revision: rev, data};
    }
    return data;
  }

  function fetchValues(): Promise<Record<string, string> | undefined> {
    const rev = revision;
    if (values?.revision === rev) {
      return Promise.resolve(values.data);
    }
    if (pending?.revision === rev) {
      return pending.promise;
    }
    error = "";
    const promise = read(rev).catch((e: unknown) => {
      error = `Could not read the values: ${e instanceof Error ? e.message : String(e)}`;
      return undefined;
    });
    pending = {revision: rev, promise};
    void promise.finally(() => {
      if (pending?.promise === promise) {
        pending = undefined;
      }
    });
    return promise;
  }

  function decode(b64: string): string {
    try {
      return atob(b64);
    } catch {
      return b64;
    }
  }

  async function toggleReveal(key: string) {
    if (revealed.has(key)) {
      revealed = toggleSet(revealed, key);
      return;
    }
    busy = key;
    const data = await fetchValues();
    busy = null;
    if (data) {
      revealed = toggleSet(revealed, key);
    }
  }

  async function copyDecoded(key: string) {
    busy = key;
    const data = await fetchValues();
    busy = null;
    if (!data) {
      return;
    }
    try {
      await copyText(decode(data[key] ?? ""));
      copied = key;
      setTimeout(() => {
        copied = null;
      }, 2000);
    } catch {
      // clipboard unavailable
    }
  }
</script>

<div class="flex flex-col gap-4 p-4 overflow-auto h-full" data-live-secret>
  <div class="flex items-center gap-2">
    <span class="text-xs text-muted">Type</span>
    <span class="text-xs bg-surface-hover border border-border rounded px-2 py-0.5">{secretType}</span>
  </div>

  {#if error}
    <p role="alert" class="text-xs text-destructive">{error}</p>
  {/if}

  {#if keys.length === 0}
    <p class="text-sm text-muted">No data</p>
  {:else}
    <section>
      <div class="flex items-center justify-between mb-2">
        <SectionHeader>Data ({keys.length} {keys.length === 1 ? 'key' : 'keys'})</SectionHeader>
        <span class="text-xs text-muted">Values are read from the cluster when revealed</span>
      </div>
      <div class="flex flex-col gap-2">
        {#each keys as key (key)}
          {@const isRevealed = revealed.has(key) && values !== undefined}
          <div class="bg-surface border border-border rounded-lg overflow-hidden">
            <div class="flex items-center justify-between px-3 py-1.5 border-b border-border bg-surface-hover">
              <span class="text-xs font-medium font-mono">{key}</span>
              <div class="flex items-center gap-1">
                <button
                  type="button"
                  onclick={() => copyDecoded(key)}
                  disabled={busy === key}
                  class="p-1 rounded hover:bg-surface transition-colors text-muted hover:text-fg disabled:opacity-50"
                  title="Copy decoded value"
                  aria-label="Copy decoded value for {key}"
                >
                  {#if copied === key}
                    <Check size={12} class="text-green-500" />
                  {:else}
                    <Copy size={12} />
                  {/if}
                </button>
                <button
                  type="button"
                  onclick={() => toggleReveal(key)}
                  disabled={busy === key}
                  class="p-1 rounded hover:bg-surface transition-colors text-muted hover:text-fg disabled:opacity-50"
                  title={isRevealed ? 'Hide value' : 'Reveal value'}
                  aria-label="{isRevealed ? 'Hide' : 'Reveal'} value for {key}"
                >
                  {#if isRevealed}
                    <EyeOff size={12} />
                  {:else}
                    <Eye size={12} />
                  {/if}
                </button>
              </div>
            </div>
            <div class="px-3 py-2 text-xs font-mono">
              {#if isRevealed && values}
                <pre class="whitespace-pre-wrap break-all">{decode(values.data[key] ?? "")}</pre>
              {:else if busy === key}
                <span class="text-muted">Reading…</span>
              {:else}
                <span class="text-muted tracking-widest">••••••••</span>
              {/if}
            </div>
          </div>
        {/each}
      </div>
    </section>
  {/if}
</div>
