<script lang="ts">
  import type {Health} from "../model";
  import {HEALTH_DOT} from "./tones";

  // How an object is, as the list of its kind has it, before a link to it. A ring
  // stands for one that does not exist.
  let {health}: {health?: Health} = $props();
  const says = $derived([health?.level, health?.reason].filter(Boolean).join(": "));
</script>

{#if health}<span
    role="img"
    aria-label={says}
    title={says}
    class="inline-block w-2.5 h-2.5 me-1.5 rounded-full shrink-0 {health.level === 'missing' ? 'border-2 border-muted' : HEALTH_DOT[health.level]}"
  ></span>{/if}
