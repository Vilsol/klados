// Opt-in engines that are not ready to replace what they shadow. Kept in
// localStorage because the server config has no field for them yet; the
// desktop shell serves each launch from a new loopback port, so there a
// setting lasts until the app restarts.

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
    // storage unavailable: the setting lasts for this page only
  }
}

class Experiments {
  /** Resource lists on the realtime Session (ViewStore) instead of ResourceStore. */
  newListEngine = $state(read(NEW_LIST_ENGINE_KEY));

  setNewListEngine(on: boolean): void {
    this.newListEngine = on;
    write(NEW_LIST_ENGINE_KEY, on);
  }
}

export const experiments = new Experiments();
