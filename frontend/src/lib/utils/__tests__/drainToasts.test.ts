import {describe, it, expect, vi, beforeEach} from "vitest";
import {Events} from "@wailsio/runtime";
import {push} from "svelte-spa-router";
import {notificationStore} from "$lib/stores/notification.svelte";
import {notifyDrainEnds} from "$lib/utils/drainToasts";

vi.mock("$lib/stores/cluster.svelte", () => ({clusterStore: {label: (id: string) => (id === "k1" ? "prod" : id)}}));
vi.mock("svelte-spa-router", () => ({push: vi.fn()}));

function ended(outcome: string) {
  const call = vi.mocked(Events.On).mock.calls.find((c) => c[0] === "drain:ended");
  call?.[1]({name: "drain:ended", data: {context: "k1", node: "node-a", outcome, message: "1 of 2 pods are still on the node."}});
}

describe("notifyDrainEnds", () => {
  beforeEach(() => {
    vi.mocked(Events.On).mockClear();
    notificationStore.notifications = [];
  });

  it.each([
    ["failed", "failed"],
    ["read-only", "stopped"],
    ["disconnected", "stopped"],
  ])("raises an error toast with a way to the node for %s", (outcome, word) => {
    notifyDrainEnds();
    ended(outcome);
    const [toast] = notificationStore.notifications;
    expect(toast).toMatchObject({type: "error", message: `Drain of node-a (prod) ${word}: 1 of 2 pods are still on the node.`});
    toast.actions?.[0].onClick();
    expect(push).toHaveBeenCalledWith("/c/k1/core.v1.nodes/_/node-a");
  });

  it.each(["succeeded", "cancelled"])("is silent for %s", (outcome) => {
    notifyDrainEnds();
    ended(outcome);
    expect(notificationStore.notifications).toEqual([]);
  });
});
