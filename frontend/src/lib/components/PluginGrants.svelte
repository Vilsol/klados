<script lang="ts">
  import {TriangleAlert} from "lucide-svelte";
  import type {PluginGrant} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";

  // What a plugin may do, in klados' words, the most dangerous first.
  let {grants, marksNew = false}: {grants: PluginGrant[]; marksNew?: boolean} = $props();
</script>

{#if grants.length === 0}
  <p class="text-sm text-muted">It asks for no permissions.</p>
{:else}
  <ul class="flex flex-col gap-1.5 text-sm">
    {#each grants as grant (grant.keys.join())}
      <li class="flex gap-2" data-grant={grant.level}>
        <span class="mt-0.5 w-3.5 shrink-0 {grant.level === 'danger' ? 'text-destructive' : 'text-yellow-500'}">
          {#if grant.level === "danger" || grant.level === "change"}<TriangleAlert size={14} aria-hidden="true" />{/if}
        </span>
        <span class="min-w-0">
          <span class={grant.level === "danger" ? "font-medium text-destructive" : ""} title={grant.keys.join(", ")}>{grant.text}</span>
          {#if marksNew && grant.new}<span class="ml-1 rounded border border-border px-1 text-xs font-medium">New</span>{/if}
          {#each grant.uses ?? [] as use}<span class="block text-xs text-muted break-words">{use}</span>{/each}
          {#if grant.unused?.length}
            <span class="block text-xs text-muted">Nothing in the plugin uses {grant.unused.map((key) => key.split(":")[1] ?? key).join(", ")}.</span>
          {/if}
        </span>
      </li>
    {/each}
  </ul>
{/if}
