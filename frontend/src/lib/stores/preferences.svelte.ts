import {Events} from "@wailsio/runtime";
import {GetResolvedPrefs} from "$api/github.com/Vilsol/klados/internal/services/configservice.js";
import {getLogger} from "$lib/logger";
import type {AlignType, RenderType} from "$lib/registry/index";
import {serverMessage} from "$lib/utils/errors";

const log = getLogger("preferences");

const RETRY_FIRST_MS = 1000;
const RETRY_MAX_MS = 30_000;

export interface ResourceReqs {
  requests?: Record<string, string>;
  limits?: Record<string, string>;
}

export interface VolumeBrowserConfig {
  image?: string;
  mountPath?: string;
  readOnly?: boolean | null;
  activeDeadlineSeconds?: number | null;
  resources?: ResourceReqs | null;
  nodeSelector?: Record<string, string>;
  tolerations?: Record<string, unknown>[];
  promptBeforeSpawn?: boolean | null;
  orphanCleanupOnStartup?: string;
}

export interface ContainerStateColors {
  creating?: string;
  starting?: string;
  healthy?: string;
}

export interface UserColumn {
  id?: string;
  name: string;
  expr: string;
  renderType?: RenderType;
  width?: number;
  align?: AlignType;
  hidden?: boolean;
}

export interface ResolvedPrefs {
  theme: string;
  accentColor: string;
  fontSize: number;
  compactRows: boolean;
  readOnly: boolean;
  terminalWebGL: boolean;
  keybindings: Record<string, string> | null;
  savedFilters: Record<string, SavedFilter[]> | null;
  /** The columns that the user added in config.json, by kind. */
  userColumns?: Record<string, UserColumn[]> | null;
  favoriteNamespaces: string[] | null;
  volumeBrowser: VolumeBrowserConfig;
  containerStateColors?: ContainerStateColors;
}

export interface SavedFilter {
  name: string;
  labels?: Record<string, string>;
  annotations?: Record<string, string>;
  search?: string;
}

class PreferencesStore {
  prefs = $state<ResolvedPrefs>({
    theme: "system",
    accentColor: "",
    fontSize: 0,
    compactRows: false,
    readOnly: false,
    terminalWebGL: false,
    keybindings: null,
    savedFilters: null,
    favoriteNamespaces: null,
    volumeBrowser: {
      image: "alpine:3.25",
      mountPath: "/mnt/volume",
      orphanCleanupOnStartup: "prompt",
    },
    containerStateColors: undefined,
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
        this.prefs = resolved as ResolvedPrefs;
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
