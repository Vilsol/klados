<script lang="ts">
  import {onMount} from "svelte";
  import type {Action} from "../ui/model";
  import ActionScope from "./ActionScope.svelte";
  import type {ActionPanel} from "./use-panel.svelte";

  // An action chosen in a menu, which is gone by the time the user is asked.
  let {panel, plugin, action, ondone}: {panel: ActionPanel; plugin: string; action: Action; ondone: () => void} = $props();
  let scope: ReturnType<typeof ActionScope> | undefined;
  onMount(() => void scope?.runner.run(action).finally(ondone));
</script>

<ActionScope bind:this={scope} {panel} {plugin} />
