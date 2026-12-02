// The list engine switch. The new engine is the default; turning it off falls
// back to the old one while it still exists. The value of record is the
// server config field experimental.newListEngine (absent means on), which
// survives the desktop shell's new loopback port on every launch;
// localStorage mirrors it ("0" off, "1" on) so the first paint (and a pop-out
// window) already knows it before the config arrives.

import {GetConfig, SetNewListEngine} from "$api/github.com/Vilsol/klados/internal/services/configservice.js";

const NEW_LIST_ENGINE_KEY = "klados:experiments:newListEngine";

function read(key: string): boolean {
  try {
    return globalThis.localStorage?.getItem(key) !== "0";
  } catch {
    return true;
  }
}

function write(key: string, on: boolean): void {
  try {
    globalThis.localStorage?.setItem(key, on ? "1" : "0");
  } catch {
    // storage unavailable: the config still holds it
  }
}

interface ExperimentalConfig {
  experimental?: {newListEngine?: unknown} | null;
}

class Experiments {
  /** Resource lists and every live consumer on the realtime Session instead of ResourceStore. */
  newListEngine = $state(read(NEW_LIST_ENGINE_KEY));

  /** Adopts the server config's value; call before anything opens lists or watches. */
  async load(): Promise<void> {
    let cfg: ExperimentalConfig | null;
    try {
      cfg = (await GetConfig()) as ExperimentalConfig | null;
    } catch {
      return; // keep the mirrored value
    }
    if (!cfg) {
      return;
    }
    const on = cfg.experimental?.newListEngine !== false;
    this.newListEngine = on;
    write(NEW_LIST_ENGINE_KEY, on);
  }

  setNewListEngine(on: boolean): void {
    this.newListEngine = on;
    write(NEW_LIST_ENGINE_KEY, on);
    SetNewListEngine(on).catch(() => undefined);
  }
}

export const experiments = new Experiments();
