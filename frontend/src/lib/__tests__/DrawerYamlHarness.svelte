<script lang="ts">
  import {DetailDrawer, YAMLEditor} from "@klados/ui";

  let {item, onclose}: {item: Record<string, unknown>; onclose: () => void} = $props();
</script>

<button type="button" onkeydown={(e) => e.preventDefault()}>handles keys</button>
<div style="position: relative">
  <DetailDrawer {item} ctxName="ctx" gvr="core.v1.configmaps" {onclose}>
    {#snippet children({obj}: {obj: Record<string, unknown>})}
      <input aria-label="drawer search" />
      <YAMLEditor {obj} ctxName="ctx" gvr="core.v1.configmaps" namespace="default" name="cm" />
    {/snippet}
  </DetailDrawer>
</div>
