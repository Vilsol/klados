<script lang="ts" module>
  import type {K8sObject, ObjectStatus} from "$lib/realtime/object-store.svelte";
  import type {Target} from "./access";

  export interface Shown {
    target: Target;
    /** Empty when only its identity was asked for. */
    obj: K8sObject;
    uid: string;
    status: ObjectStatus;
    /** How often the cluster came back after it could not be reached. */
    recoveries: number;
  }
</script>

<script lang="ts">
  import {onDestroy, type Snippet, untrack} from "svelte";
  import {contextClient} from "$lib/realtime/index";
  import {ObjectStore} from "$lib/realtime/object-store.svelte";
  import {GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {outage} from "$lib/utils/connection";
  import BlockState from "../blocks/BlockState.svelte";
  import HostFrame from "./HostFrame.svelte";

  // A host block's object, followed by name for as long as the block is
  // drawn, and what there is to say when it cannot be shown. The block's
  // content stays through outages and after the object is gone.
  let {
    type,
    target,
    label,
    identity = false,
    caption = false,
    tall = false,
    own = false,
    tools,
    children,
  }: {
    type: string;
    target: Target;
    label: string;
    /** Only the object's uid is needed. */
    identity?: boolean;
    caption?: boolean;
    tall?: boolean;
    own?: boolean;
    tools?: Snippet;
    children: Snippet<[Shown]>;
  } = $props();

  const store = new ObjectStore({
    client: contextClient(),
    fallback: async (t) => ((await GetResource(t.context, t.gvr, t.namespace, t.name)) as K8sObject | null) ?? undefined,
  });
  onDestroy(() => store.close());
  $effect(() => {
    const {context, gvr, namespace, name} = target;
    untrack(() => store.open({context, gvr, namespace, name, cellsOnly: identity}));
  });

  const status = $derived(store.status);
  const phase = $derived(status.phase);
  const ready = $derived(identity ? store.seen : !!store.object);

  // The Session drops its state on a reconnect; the block's object is the same one.
  let uid = $state("");
  let recoveries = $state(0);
  let down = false;
  $effect(() => {
    if (store.uid) {
      uid = store.uid;
    }
  });
  $effect(() => {
    if (phase === "disconnected" || phase === "error" || phase === "reconnecting") {
      down = true;
    } else if (phase === "live" && down) {
      down = false;
      recoveries = untrack(() => recoveries) + 1;
    }
  });

  const absent = $derived(
    phase === "missing" || phase === "deleted"
      ? `${target.name} was not found in the cluster`
      : phase === "disconnected" || phase === "reconnecting"
        ? "the cluster cannot be reached; this appears as soon as it is back"
        : status.message,
  );
  const notice = $derived(
    phase === "deleted" ? `${target.name} no longer exists in the cluster. This is the last of it.` : (outage(clusterStore.connectionStatus[target.context], phase, "state")?.message ?? (phase === "live" ? "" : status.message)),
  );
</script>

{#if ready}
  <HostFrame {label} caption={caption || !target.self} {tall} {own} {notice} {tools}>
    {@render children({
      get target() {
        return target;
      },
      get obj() {
        return store.object ?? {};
      },
      get uid() {
        return uid || store.uid;
      },
      get status() {
        return status;
      },
      get recoveries() {
        return recoveries;
      },
    })}
  </HostFrame>
{:else if phase === "connecting" || phase === "syncing" || phase === "live"}
  <BlockState {type} state="pending" />
{:else}
  <BlockState {type} state={phase === "failed" ? "error" : "unavailable"} error={absent} />
{/if}
