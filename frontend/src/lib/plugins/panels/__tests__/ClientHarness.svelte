<script lang="ts">
  import type {Component} from "svelte";
  import {provideClient} from "$lib/realtime";
  import type {RealtimeClient} from "$lib/realtime/client";

  // A part of the window over a scripted Session.
  let {client, of, given = {}}: {client: RealtimeClient; of: Component<Record<string, unknown>>; given?: Record<string, unknown>} = $props();
  // svelte-ignore state_referenced_locally
  provideClient(client);
  const Part = $derived(of);
</script>

<Part {...given} />
