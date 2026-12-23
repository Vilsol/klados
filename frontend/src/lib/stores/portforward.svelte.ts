import {Events} from "@wailsio/runtime";
import {ListForwards} from "$api/github.com/Vilsol/klados/internal/services/portforwardservice.js";
import {notificationStore} from "$lib/stores/notification.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {getLogger} from "$lib/logger";
import {Order} from "$lib/utils/order";
import {type ForwardSpec, isTerminal, targetLabel} from "$lib/utils/portforward";

export type {ForwardSpec} from "$lib/utils/portforward";

const log = getLogger("portforward-store");

class PortForwardStore {
  // Live state of every enabled forward, keyed by context id.
  byContext = $state<Record<string, ForwardSpec[]>>({});

  private subscriptions = new Map<string, () => void>();
  private refcounts: Record<string, number> = {};
  private orders = new Map<string, Order>();

  async subscribe(ctxName: string): Promise<() => void> {
    if (!ctxName) {
      return () => {};
    }

    if (this.subscriptions.has(ctxName)) {
      this.refcounts[ctxName] = (this.refcounts[ctxName] ?? 0) + 1;
      log.debug("subscribe", {ctx: ctxName, refcount: this.refcounts[ctxName]});
      return this.releaseOnce(ctxName);
    }

    this.refcounts[ctxName] = 1;
    log.debug("subscribe", {ctx: ctxName, refcount: 1, first: true});
    const unsub = Events.On(`portforward:${ctxName}:updated`, (wailsEvent: {data?: unknown}) => {
      const isArray = Array.isArray(wailsEvent?.data);
      log.debug("updated event", {ctx: ctxName, isArray, count: isArray ? (wailsEvent.data as unknown[]).length : -1});
      if (Array.isArray(wailsEvent?.data)) {
        this.order(ctxName).ask()();
        this.apply(ctxName, wailsEvent.data as ForwardSpec[]);
      } else {
        this.reload(ctxName);
      }
    });
    const unsubOpen = Events.On("events:missed", () => void this.reload(ctxName));
    this.subscriptions.set(ctxName, () => {
      unsub();
      unsubOpen();
    });
    const release = this.releaseOnce(ctxName);
    await this.reload(ctxName);
    return release;
  }

  private order(ctxName: string): Order {
    let order = this.orders.get(ctxName);
    if (!order) {
      order = new Order();
      this.orders.set(ctxName, order);
    }
    return order;
  }

  private releaseOnce(ctxName: string): () => void {
    let released = false;
    return () => {
      if (released) {
        log.warn("release called twice", {ctx: ctxName});
        return;
      }
      released = true;
      this.release(ctxName);
    };
  }

  private release(ctxName: string) {
    const remaining = (this.refcounts[ctxName] ?? 1) - 1;
    log.debug("release", {ctx: ctxName, remaining});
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
    const newest = this.order(ctxName).ask();
    try {
      const result = await ListForwards(ctxName);
      if (!newest()) {
        return;
      }
      log.debug("reload", {ctx: ctxName, count: (result ?? []).length});
      this.apply(ctxName, (result ?? []) as ForwardSpec[]);
    } catch (e: unknown) {
      log.warn("reload failed", {ctx: ctxName, error: String(e)});
    }
  }

  /** Replace a subscribed context's list with a fresh ListForwards result or event snapshot. */
  apply(ctxName: string, list: ForwardSpec[]) {
    if (!this.subscriptions.has(ctxName)) {
      log.debug("apply dropped, context not subscribed", {ctx: ctxName, count: list.length});
      return;
    }
    const prev = this.byContext[ctxName];
    if (prev) {
      const before = new Map(prev.map((f) => [f.id, f.status]));
      for (const f of list) {
        if (isTerminal(f.status) && before.get(f.id) !== f.status) {
          const what = f.status === "target-gone" ? "its target is gone" : "it failed";
          notificationStore.error(`Port forward ${targetLabel(f)} on ${clusterStore.label(ctxName)} stopped: ${what}`, f.error);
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
