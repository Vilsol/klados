<script lang="ts">
  import {onMount} from "svelte";

  // build/notices writes it into a build that is handed out.
  const FILE = "third-party-notices.txt";

  let text = $state("");
  let missing = $state(false);

  onMount(() => {
    (async () => {
      try {
        const answer = await fetch(FILE);
        // The development server answers any path with the page of the app.
        if (!(answer.ok && answer.headers.get("Content-Type")?.startsWith("text/plain"))) {
          throw new Error(answer.statusText);
        }
        text = await answer.text();
      } catch {
        missing = true;
      }
    })();
  });
</script>

<div class="flex h-full flex-col gap-4">
  <h2 class="text-base font-medium text-fg">Open source licences</h2>
  <p class="text-sm text-muted-foreground">
    klados is licensed under the Apache License, Version 2.0. It contains software of others, under the licences below.
  </p>
  {#if missing}
    <p class="text-sm text-muted-foreground">This build has no list of them. The packages of klados do.</p>
  {:else}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex (it scrolls) -->
    <pre
      class="min-h-0 flex-1 overflow-auto rounded border border-border bg-surface p-3 font-mono text-xs text-fg"
      role="region"
      aria-label="Licences"
      tabindex="0"
    >{text}</pre>
  {/if}
</div>
