// Opt-in engines that are not ready to replace what they shadow. The value
// of record is the server config field experimental.newListEngine, which
// survives the desktop shell's new loopback port on every launch;
// localStorage mirrors it so the first paint (and a pop-out window) already
// knows it before the config arrives.

import {GetConfig, SetNewListEngine} from "$api/github.com/Vilsol/klados/internal/services/configservice.js";

const NEW_LIST_ENGINE_KEY = "klados:experiments:newListEngine";

function read(key: string): boolean {
  try {
    return globalThis.localStorage?.getItem(key) === "1";
  } catch {
    return false;
  }
}

function write(key: string, on: boolean): void {
  try {
    if (on) {
      globalThis.localStorage?.setItem(key, "1");
    } else {
      globalThis.localStorage?.removeItem(key);
    }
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
    try {
      const cfg = (await GetConfig()) as ExperimentalConfig | null;
      const on = cfg?.experimental?.newListEngine;
      if (typeof on === "boolean") {
        this.newListEngine = on;
        write(NEW_LIST_ENGINE_KEY, on);
      }
    } catch {
      // keep the mirrored value
    }
  }

  setNewListEngine(on: boolean): void {
    this.newListEngine = on;
    write(NEW_LIST_ENGINE_KEY, on);
    SetNewListEngine(on).catch(() => undefined);
  }
}

export const experiments = new Experiments();
