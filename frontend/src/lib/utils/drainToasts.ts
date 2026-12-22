import {Events} from "@wailsio/runtime";
import {push} from "svelte-spa-router";
import type {DrainOutcome} from "$api/github.com/Vilsol/klados/internal/services/drainservice.js";
import {paths} from "$lib/paths";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";

interface DrainEnded {
  context: string;
  node: string;
  outcome: DrainOutcome;
  message: string;
}

/** Tells the user, wherever they are, that a drain did not empty its node; returns the remover. */
export function notifyDrainEnds(): () => void {
  return Events.On("drain:ended", ({data}: {data: DrainEnded}) => {
    if (data.outcome === "succeeded" || data.outcome === "cancelled") {
      return;
    }
    const what = data.outcome === "failed" ? "failed" : "stopped";
    notificationStore.push(`Drain of ${data.node} (${clusterStore.label(data.context)}) ${what}: ${data.message}`, "error", {
      actions: [{label: "Open node", onClick: () => push(paths.detail(data.context, "core.v1.nodes", "", data.node))}],
    });
  });
}
