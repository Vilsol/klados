<script module lang="ts">
  /** How it breaks; "" for not at all. */
  export type Way = "" | "render" | "update" | "effect" | "effect again" | "mount" | "derived" | "cleanup" | "end" | "handler";
  export const on: {way: Way; made: number} = {way: "", made: 0};
</script>

<script lang="ts">
  import {onMount} from "svelte";

  let {n = 0, label = "breaks"}: {n?: number; label?: string} = $props();
  const now = (way: Way) => {
    if (on.way === way) {
      throw new TypeError("on purpose");
    }
  };
  now("render");
  on.made++;
  onMount(() => {
    now("mount");
    return () => now("end");
  });
  $effect(() => now(n > 0 ? "effect again" : "effect"));
  $effect(() => {
    void n;
    return () => now("cleanup");
  });
  // An effect goes on after an error in what it reads, and has one of its own.
  const read = $derived.by(() => {
    now("derived");
    return {n};
  });
  $effect(() => void read.n);
  const text = $derived.by(() => {
    if (n > 0) {
      now("update");
    }
    return `${label} ${n}`;
  });
</script>

<button data-testid="breaks" onclick={() => now("handler")}>{text}</button>
