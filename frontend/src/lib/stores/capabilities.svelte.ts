import {Events} from "@wailsio/runtime";
import {GetCapabilities} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";
import {Order} from "$lib/utils/order";

export interface Capabilities {
  portForwarding: boolean;
  osWindows: boolean;
  nativeDialogs: boolean;
  mode: string;
  logFile: string;
  second: boolean;
}

const RETRY_MS = 2000;

/**
 * What this deployment supports. Desktop mode exposes native dialogs, real
 * OS pop-out windows, and port-forwarding; the hosted server does not, and
 * the UI falls back to web equivalents (file inputs, window.open) or hides
 * the feature. Defaults are the conservative web set until the RPC resolves.
 */
class CapabilitiesStore {
  portForwarding = $state(false);
  osWindows = $state(false);
  nativeDialogs = $state(false);
  mode = $state("");
  /** Path of the log file; empty in a server, which logs to stderr only. */
  logFile = $state("");
  /** Another klados has the settings: what is changed in this one is not saved, until that one ends. */
  second = $state(false);
  loaded = $state(false);
  #order = new Order();

  constructor() {
    if (typeof window !== "undefined") {
      this.load();
      for (const topic of ["app:second", "events:open"]) {
        Events.On(topic, () => this.load());
      }
    }
  }

  private load() {
    const newest = this.#order.ask();
    GetCapabilities()
      .then((caps) => {
        if (!newest()) {
          return;
        }
        this.portForwarding = !!caps?.portForwarding;
        this.osWindows = !!caps?.osWindows;
        this.nativeDialogs = !!caps?.nativeDialogs;
        this.mode = caps?.mode ?? "";
        this.logFile = caps?.logFile ?? "";
        this.second = !!caps?.second;
      })
      .catch(() => {
        setTimeout(() => this.load(), RETRY_MS);
      })
      .finally(() => {
        this.loaded = true;
      });
  }
}

export const capabilitiesStore = new CapabilitiesStore();
