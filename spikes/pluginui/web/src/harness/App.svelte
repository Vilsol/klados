<script lang="ts">
  import Notification from "$ui/Notification.svelte";
  import models from "../models.json";
  import ConfirmHost from "../render/ConfirmHost.svelte";
  import type {Entry} from "../render/model";
  import SlotChrome from "./SlotChrome.svelte";

  const entries = models as unknown as Entry[];
  const only = new URLSearchParams(location.search).get("entry");
  const shown = only ? entries.filter((e) => e.name === only) : entries;
</script>

{#snippet card(e: Entry)}
  <section id={e.name} class="space-y-3 scroll-mt-4" data-entry={e.name}>
    <div class="flex items-baseline gap-3 flex-wrap">
      <h2 class="text-sm font-semibold">{e.title}</h2>
      {#if e.variant}<span class="px-1.5 py-0.5 text-xs rounded border bg-muted/10 border-border text-muted">{e.variant}</span>{/if}
      <a class="text-xs text-muted hover:text-accent" href="?entry={encodeURIComponent(e.name)}">{e.name}</a>
    </div>
    {#if e.diags?.length}
      <pre class="text-xs text-amber-500 whitespace-pre-wrap">{JSON.stringify(e.diags, null, 2)}</pre>
    {/if}
    <SlotChrome view={e.view} now={Date.parse(e.now)} />
  </section>
{/snippet}

{#if only}
  <main class="p-6">
    {#each shown as e (e.name)}{@render card(e)}{:else}
      <p class="text-sm text-destructive">No entry named {only}</p>
    {/each}
  </main>
{:else}
  <div class="flex">
    <nav class="w-64 shrink-0 border-r border-border bg-surface p-3 sticky top-0 self-start h-screen overflow-y-auto">
      <h1 class="text-sm font-semibold mb-3">Plugin UI templates</h1>
      <ul class="space-y-0.5 text-xs">
        {#each shown as e (e.name)}
          <li>
            <a class="block px-2 py-1 rounded text-muted hover:text-fg hover:bg-surface-hover" href="#{e.name}">
              {e.title}{#if e.variant}<span class="block text-[11px] opacity-70">{e.variant}</span>{/if}
            </a>
          </li>
        {/each}
      </ul>
    </nav>
    <main class="flex-1 min-w-0 p-6 space-y-10">
      {#each shown as e (e.name)}{@render card(e)}{/each}
    </main>
  </div>
{/if}

<ConfirmHost />
<Notification />
