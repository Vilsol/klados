<script lang="ts">
  import type {ComponentProps} from "svelte";
  import {provideClient} from "$lib/realtime/index";
  import type {RealtimeClient} from "$lib/realtime/client";
  import {Panel} from "../../index";

  // A panel over a FixtureCluster, for the tests and the gallery.
  let {client, ...panel}: {client?: RealtimeClient} & ComponentProps<typeof Panel> = $props();
  // svelte-ignore state_referenced_locally
  if (client) {
    provideClient(client);
  }
</script>

<Panel {...panel} />
