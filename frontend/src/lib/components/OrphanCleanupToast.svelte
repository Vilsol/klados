<script lang="ts">
  import {onMount} from "svelte";
  import {Events} from "@wailsio/runtime";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {
    CleanupOrphans,
    TriggerOrphanScan,
  } from "$api/github.com/Vilsol/klados/internal/services/volumebrowserservice.js";
  import {GetResolvedPrefs} from "$api/github.com/Vilsol/klados/internal/services/configservice.js";
  import type {OrphanPodDTO} from "$api/github.com/Vilsol/klados/internal/services/models.js";
  import {ConnectionStatus} from "$api/github.com/Vilsol/klados/internal/cluster/models.js";
  import {getLogger} from "$lib/logger";
  import {serverMessage} from "$lib/utils/errors";

  const log = getLogger("volumebrowser.orphans");

  const subscriptions = new Map<string, () => void>();

  // De-dup window: if the push-event fires shortly after the pull on-mount, we
  // don't want to show two toasts for the same orphan set. Keyed by ctxName.
  const lastShown = new Map<string, {names: Set<string>; at: number}>();
  const DEDUP_WINDOW_MS = 30_000;

  function isSubset(incoming: string[], prior: Set<string>): boolean {
    if (incoming.length === 0) return true;
    for (const n of incoming) {
      if (!prior.has(n)) return false;
    }
    return true;
  }

  const UNSURE =
    "An older klados made them, or one that keeps its state elsewhere, such as on another machine of this name. Delete them only if no klados uses them any more.";

  const pods = (n: number) => `volume browser pod${n === 1 ? "" : "s"}`;

  async function showOrphanToast(ctxName: string, orphans: OrphanPodDTO[]) {
    if (orphans.length === 0) return;
    // A read-only cluster refuses the clean-up: it is not offered there.
    const readOnly = await GetResolvedPrefs(ctxName)
      .then((p) => p?.readOnly === true)
      .catch(() => false);

    const names = orphans.map((o) => o.podName);
    const prev = lastShown.get(ctxName);
    const now = Date.now();
    if (prev && now - prev.at < DEDUP_WINDOW_MS && isSubset(names, prev.names)) {
      log.info("suppressing duplicate orphan toast", {ctxName, count: orphans.length});
      return;
    }
    lastShown.set(ctxName, {names: new Set(names), at: now});

    const on = `on ${clusterStore.label(ctxName)}`;
    const sure = orphans.filter((o) => !o.unsure);
    const unsure = orphans.filter((o) => o.unsure);
    if (sure.length > 0) {
      ask(ctxName, sure, `Found ${sure.length} leftover ${pods(sure.length)} ${on}`, "Clean up", readOnly);
    }
    if (unsure.length > 0) {
      ask(ctxName, unsure, `${unsure.length} ${pods(unsure.length)} ${on} may be left over`, "Delete", readOnly, UNSURE);
    }
  }

  function ask(ctxName: string, orphans: OrphanPodDTO[], title: string, label: string, readOnly: boolean, note = "") {
    const lines = orphans.map((o) => `${o.namespace}/${o.podName} (pvc ${o.pvcName})`);
    if (note) {
      lines.push(note);
    }
    if (readOnly) {
      lines.push("The cluster is read-only: turn read-only off to clean them up.");
    }
    let toastId = "";
    const cleanUp = {
      label,
      onClick: () => {
        const asked = orphans.filter((o) => o.unsure).map((o) => `${o.namespace}/${o.podName}`);
        CleanupOrphans(ctxName, asked).catch((err: unknown) => {
          log.error("CleanupOrphans failed", err);
          notificationStore.error(`Failed to clean up orphans on ${clusterStore.label(ctxName)}`, serverMessage(err));
        });
      },
    };
    const dismiss = {
      label: "Dismiss",
      onClick: () => {
        notificationStore.dismiss(toastId);
      },
    };
    toastId = notificationStore.push(title, "info", {details: lines.join("\n"), actions: readOnly ? [dismiss] : [cleanUp, dismiss]});
  }

  function subscribe(ctxName: string) {
    if (subscriptions.has(ctxName)) {
      return;
    }
    const unsub = Events.On(`volumebrowser:orphans:${ctxName}`, (wailsEvent: {data?: OrphanPodDTO[]}) => {
      const orphans = wailsEvent.data ?? [];
      void showOrphanToast(ctxName, orphans);
    });
    subscriptions.set(ctxName, unsub);
  }

  async function pullForConnectedContexts() {
    for (const ctx of clusterStore.contexts) {
      if (ctx.status !== ConnectionStatus.StatusConnected || ctx.forForwards) continue;
      try {
        const orphans = (await TriggerOrphanScan(ctx.id)) as OrphanPodDTO[];
        if (orphans && orphans.length > 0) {
          void showOrphanToast(ctx.id, orphans);
        }
      } catch (err) {
        log.error("TriggerOrphanScan failed", {ctxName: ctx.id, err: String(err)});
      }
    }
  }

  onMount(() => {
    // Pull on mount for any already-connected context — covers the auto-reconnect
    // startup path where OnClusterConnected fires before this component subscribes.
    void pullForConnectedContexts();
    return () => {
      for (const unsub of subscriptions.values()) {
        unsub();
      }
      subscriptions.clear();
    };
  });

  $effect(() => {
    for (const ctx of clusterStore.contexts) {
      subscribe(ctx.id);
    }
  });
</script>
