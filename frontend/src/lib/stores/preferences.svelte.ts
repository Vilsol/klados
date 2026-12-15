import {Events} from "@wailsio/runtime";
import {GetResolvedPrefs} from "$api/github.com/Vilsol/klados/internal/services/configservice.js";
import {getLogger} from "$lib/logger";

const log = getLogger("preferences");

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

export interface ResolvedPrefs {
  theme: string;
  accentColor: string;
  fontSize: number;
  compactRows: boolean;
  readOnly: boolean;
  terminalWebGL: boolean;
  keybindings: Record<string, string> | null;
  savedFilters: Record<string, SavedFilter[]> | null;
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
      image: "alpine:edge",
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

  async load(ctxName: string) {
    this.activeContext = ctxName;
    const seq = ++this.loadSeq;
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
    } catch (e) {
      log.error("Failed to load preferences", {error: String(e)});
    }
  }

  subscribe() {
    this.unsub = Events.On("config:updated", () => {
      this.load(this.activeContext);
    });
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
