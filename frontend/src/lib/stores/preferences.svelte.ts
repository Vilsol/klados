import {Events} from "@wailsio/runtime";
import {GetResolvedPrefs} from "$api/github.com/Vilsol/klados/internal/services/configservice.js";
import type {ContainerStateColors, ResolvedPrefs, SavedFilter, UserColumn, VolumeBrowserConfig} from "$api/github.com/Vilsol/klados/internal/config/models.js";
import {getLogger} from "$lib/logger";
import {serverMessage} from "$lib/utils/errors";

const log = getLogger("preferences");

const RETRY_FIRST_MS = 1000;
const RETRY_MAX_MS = 30_000;

export type {ContainerStateColors, ResolvedPrefs, SavedFilter, UserColumn, VolumeBrowserConfig};

class PreferencesStore {
  prefs = $state<ResolvedPrefs>({
    theme: "system",
    accentColor: "",
    fontSize: 0,
    compactRows: false,
    readOnly: false,
    terminalWebGL: false,
    volumeBrowser: {
      image: "alpine:3.25",
      mountPath: "/mnt/volume",
      orphanCleanupOnStartup: "prompt",
    },
  });

  private activeContext = "";
  private unsub: (() => void) | undefined;
  private loadSeq = 0;
  // The context whose resolved prefs are in prefs; null until one load
  // answered. A guard that needs the current context's prefs (read-only)
  // must not act on another's while a load is in flight.
  forContext = $state<string | null>(null);
  // Why the last load failed, while it is retried; null once one answered.
  loadError = $state<string | null>(null);
  private retryTimer: ReturnType<typeof setTimeout> | undefined;
  private retryDelay = RETRY_FIRST_MS;

  async load(ctxName: string) {
    if (ctxName !== this.activeContext) {
      this.retryDelay = RETRY_FIRST_MS;
    }
    this.activeContext = ctxName;
    const seq = ++this.loadSeq;
    clearTimeout(this.retryTimer);
    try {
      const resolved = await GetResolvedPrefs(ctxName);
      // A later load (another context, or config:updated) owns prefs now.
      if (seq !== this.loadSeq) {
        return;
      }
      if (resolved) {
        this.prefs = resolved;
        this.forContext = ctxName;
      }
      this.loadError = null;
      this.retryDelay = RETRY_FIRST_MS;
    } catch (e) {
      log.error("Failed to load preferences", {error: String(e)});
      if (seq !== this.loadSeq) {
        return;
      }
      // Writes stay off until the context's own settings are known (its
      // read-only flag among them): try again, backing off.
      this.loadError = serverMessage(e);
      const delay = this.retryDelay;
      this.retryDelay = Math.min(delay * 2, RETRY_MAX_MS);
      this.retryTimer = setTimeout(() => {
        if (seq === this.loadSeq) {
          void this.load(ctxName);
        }
      }, delay);
    }
  }

  subscribe() {
    const load = () => void this.load(this.activeContext);
    const unsubs = [Events.On("config:updated", load), Events.On("events:missed", load)];
    this.unsub = () => {
      for (const unsub of unsubs) {
        unsub();
      }
    };
  }

  destroy() {
    this.unsub?.();
  }

  getKeybinding(actionID: string): string | undefined {
    return this.prefs.keybindings?.[actionID];
  }

  getSavedFilters(gvr: string): SavedFilter[] {
    return this.prefs.savedFilters?.[gvr] ?? [];
  }
}

export const preferencesStore = new PreferencesStore();
