import {Events} from "@wailsio/runtime";
import {ListForwards} from "$api/github.com/Vilsol/klados/internal/services/portforwardservice.js";
import {notificationStore} from "$lib/stores/notification.svelte";
import {type ForwardSpec, isTerminal, targetLabel} from "$lib/utils/portforward";

export type {ForwardSpec} from "$lib/utils/portforward";

class PortForwardStore {
  // Live state of every enabled forward, keyed by context name.
  byContext = $state<Record<string, ForwardSpec[]>>({});

  private subscriptions = new Map<string, () => void>();
  private refcounts: Record<string, number> = {};

  async subscribe(ctxName: string): Promise<() => void> {
    if (!ctxName) {
      return () => {};
    }

    if (this.subscriptions.has(ctxName)) {
      this.refcounts[ctxName] = (this.refcounts[ctxName] ?? 0) + 1;
      return () => this.release(ctxName);
    }

    this.refcounts[ctxName] = 1;
    const unsub = Events.On(`portforward:${ctxName}:updated`, (wailsEvent: {data?: unknown}) => {
      if (Array.isArray(wailsEvent?.data)) {
        this.apply(ctxName, wailsEvent.data as ForwardSpec[]);
      } else {
        this.reload(ctxName);
      }
    });
    this.subscriptions.set(ctxName, unsub);
    await this.reload(ctxName);
    return () => this.release(ctxName);
  }

  private release(ctxName: string) {
    const remaining = (this.refcounts[ctxName] ?? 1) - 1;
    if (remaining > 0) {
      this.refcounts[ctxName] = remaining;
      return;
    }
    delete this.refcounts[ctxName];
    this.subscriptions.get(ctxName)?.();
    this.subscriptions.delete(ctxName);
    const next = {...this.byContext};
    delete next[ctxName];
    this.byContext = next;
  }

  async reload(ctxName: string) {
    try {
      const result = await ListForwards(ctxName);
      this.apply(ctxName, (result ?? []) as ForwardSpec[]);
    } catch {
      // the next event or subscribe re-lists
    }
  }

  /** Replace a subscribed context's list with a fresh ListForwards result or event snapshot. */
  apply(ctxName: string, list: ForwardSpec[]) {
    if (!this.subscriptions.has(ctxName)) {
      return;
    }
    const prev = this.byContext[ctxName];
    if (prev) {
      const before = new Map(prev.map((f) => [f.id, f.status]));
      for (const f of list) {
        if (isTerminal(f.status) && before.get(f.id) !== f.status) {
          const what = f.status === "target-gone" ? "its target is gone" : "it failed";
          notificationStore.error(`Port forward ${targetLabel(f)} stopped: ${what}`, f.error);
        }
      }
    }
    this.byContext = {...this.byContext, [ctxName]: list};
  }

  /** Forwards targeting the given pod: direct pod targets and selector targets that resolved to it. */
  forPod(ctxName: string, namespace: string, podName: string): ForwardSpec[] {
    const list = this.byContext[ctxName] ?? [];
    return list.filter((f) => {
      if (f.namespace !== namespace) {
        return false;
      }
      if (f.targetKind === "pod" || f.targetKind === "statefulpod") {
        return f.targetName === podName;
      }
      return f.podName === podName;
    });
  }
}

export const portForwardStore = new PortForwardStore();
