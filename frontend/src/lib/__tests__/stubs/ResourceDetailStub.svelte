<script lang="ts">
  import {YAMLEditor} from "@klados/ui";
  import type {KubernetesResource} from "$lib/types";

  let {
    obj,
    gvr,
    deleted = false,
    onopenresource,
  }: {
    obj: KubernetesResource;
    gvr: string;
    deleted?: boolean;
    onopenresource?: (gvr: string, namespace: string, name: string) => void;
  } = $props();
</script>

<div data-testid="detail">{gvr}|{obj.kind}/{obj.metadata?.name}@{obj.metadata?.resourceVersion}|{deleted ? "deleted" : "live"}</div>
<button type="button" onclick={() => onopenresource?.("core.v1.services", obj.metadata?.namespace ?? "", obj.metadata?.name ?? "")}>
  open service
</button>
{#key obj.metadata?.uid}
  <YAMLEditor {obj} ctxName="ctx" {gvr} namespace={obj.metadata?.namespace ?? ""} name={obj.metadata?.name ?? ""} />
{/key}
