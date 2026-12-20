<script lang="ts">
  import {FIXTURE_NOW, VALUE_FIXTURES, type ValueFixture} from "./fixtures";
  import type {ValueHandlers} from "./handlers";
  import Value from "./Value.svelte";

  // Every fixture drawn once, for the value tests and the conformance harness
  // (T36). Not part of the app: nothing routes here.
  let {fixtures = VALUE_FIXTURES, now = FIXTURE_NOW, ...handlers}: {fixtures?: ValueFixture[]; now?: number} & ValueHandlers = $props();
</script>

<dl class="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-2 p-4 text-sm text-fg bg-bg">
  {#each fixtures as f (f.id)}
    <dt class="text-muted font-mono">{f.id}</dt>
    <dd data-fixture={f.id}><Value value={f.value} {now} name={f.name} points={f.points} {...handlers} /></dd>
  {/each}
</dl>
