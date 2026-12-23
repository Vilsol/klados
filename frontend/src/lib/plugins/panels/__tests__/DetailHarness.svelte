<script lang="ts">
  import ResourceDetail from "$lib/components/ResourceDetail.svelte";
  import {fakeLiveDetail} from "$lib/__tests__/stubs/LiveDetailHarness.svelte";
  import {provideClient} from "$lib/realtime";
  import type {RealtimeClient} from "$lib/realtime/client";
  import {setLiveDetail} from "$lib/realtime/live-detail";
  import type {DescriptorDef} from "$lib/registry/index";
  import type {KubernetesResource} from "$lib/types";

  // The detail page of a node, over a scripted Session.
  let {client, node, panels = ["overview", "drain", "crd-schema"], deleted = false, onopenresource}: {client: RealtimeClient; node: KubernetesResource; panels?: string[]; deleted?: boolean; onopenresource?: (gvr: string, namespace: string, name: string) => void} = $props();
  // svelte-ignore state_referenced_locally
  provideClient(client);
  setLiveDetail(fakeLiveDetail({Status: "Ready", Kernel: "6.1"}));
  // svelte-ignore state_referenced_locally
  const descriptor = {
    group: "",
    version: "v1",
    resource: "nodes",
    kind: "Node",
    gvr: "core.v1.nodes",
    columns: [],
    overviewFields: [
      {label: "Status", expr: "", renderType: "text"},
      {label: "Kernel", expr: "", renderType: "text"},
    ],
    detailPanels: panels,
    actions: [],
  } as unknown as DescriptorDef;
</script>

<ResourceDetail obj={node} {descriptor} ctxName="k1" gvr="core.v1.nodes" namespace="" name={node.metadata.name} {deleted} {onopenresource} />
