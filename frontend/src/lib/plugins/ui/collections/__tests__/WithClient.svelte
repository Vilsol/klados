<script lang="ts">
  import {type ComponentProps, untrack} from "svelte";
  import {provideClient} from "$lib/realtime";
  import type {RealtimeClient} from "$lib/realtime/client";
  import {Panel} from "../../index";

  let {client, ...panel}: {client: RealtimeClient} & ComponentProps<typeof Panel> = $props();
  provideClient(untrack(() => client));
</script>

<Panel {...panel} />
