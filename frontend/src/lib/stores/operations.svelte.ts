import {Events} from "@wailsio/runtime";
import {SvelteSet} from "svelte/reactivity";
import {CancelOperation, ListOperations} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
import type {Operation as Listed} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
import {notificationStore} from "$lib/stores/notification.svelte";
import {serverMessage} from "$lib/utils/errors";

export type Operation = Listed;

/** How long one that went well stays on screen. */
const DONE_MS = 10_000;
/** While one runs the list is read this often too: an event is lost when the connection drops. */
const POLL_MS = 5000;

/** What plugins go on with after a click (PLUGIN_UI.md 6.3), whichever window began it. */
class OperationsStore {
  /** The newest first, as the server has them. */
  list = $state.raw<Operation[]>([]);
  /** Those of which this window tells: they ran while it was open. */
  readonly #here = new SvelteSet<string>();
  readonly shown = $derived(this.list.filter((o) => this.#here.has(o.id)).reverse());
  #asked = 0;
  #answered = 0;
  #poll: ReturnType<typeof setTimeout> | undefined;

  /** Follows the operations; returns what ends that. */
  watch(): () => void {
    this.#load();
    const off = Events.On("plugin:operations", () => this.#load());
    return () => {
      off();
      clearTimeout(this.#poll);
    };
  }

  /** A click in this window began it. It may have ended before the list is here. */
  began(id: string): void {
    this.#here.add(id);
  }

  dismiss(id: string): void {
    this.#here.delete(id);
  }

  async cancel(op: Operation): Promise<void> {
    try {
      await CancelOperation(op.id);
    } catch (e) {
      notificationStore.error(`${op.label} was not cancelled: ${serverMessage(e)}`);
    }
  }

  async #load(): Promise<void> {
    const ask = ++this.#asked;
    const list = await ListOperations().catch(() => undefined);
    if (ask < this.#answered) {
      return;
    }
    this.#answered = ask;
    if (list) {
      this.#take(list);
    }
    clearTimeout(this.#poll);
    if (this.list.some((o) => o.status === "running")) {
      this.#poll = setTimeout(() => this.#load(), POLL_MS);
    }
  }

  #take(list: Operation[]): void {
    const ended = new Set(this.list.filter((o) => o.status !== "running").map((o) => o.id));
    for (const o of list) {
      if (o.status === "running") {
        this.#here.add(o.id);
      } else if (o.status === "ok" && !ended.has(o.id)) {
        setTimeout(() => this.dismiss(o.id), DONE_MS);
      }
    }
    this.list = list;
  }
}

export const operationsStore = new OperationsStore();
