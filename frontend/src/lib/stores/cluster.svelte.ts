import {Events} from "@wailsio/runtime";
import {
  ListContexts,
  Connect,
  Visit,
  Disconnect,
  Activate,
  Deactivate,
  ListNamespaces,
  CreateNamespace,
  DeleteNamespace,
  SwitchNamespace,
  GetActiveNamespace,
  ListKubeconfigIssues,
  DismissTLSNotice,
} from "$api/github.com/Vilsol/klados/internal/services/clusterservice.js";
import {SetReadOnly, SetLastActiveContext} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";
import {GetConfig} from "$api/github.com/Vilsol/klados/internal/services/configservice.js";
import {getLogger} from "$lib/logger";
import {serverMessage} from "$lib/utils/errors";
import {Order} from "$lib/utils/order";
import {paths} from "$lib/paths";
import {preferencesStore} from "./preferences.svelte";
import {realtimeClient} from "$lib/realtime/index";
import {LiveNamespaces} from "$lib/realtime/namespace-list.svelte";

const log = getLogger("cluster");
// biome-ignore lint/style/noExportedImports: re-exported for consumers
import {type KubeContext, type Problem, ConnectionStatus} from "$api/github.com/Vilsol/klados/internal/cluster/models.js";
import {buildKindGVRMap, resolveGVR} from "$lib/utils/relationships";
import {contextLabel, matchContextRef, migrateContextRef, type ContextRefMatch} from "./context-refs";
import {descriptorRegistry} from "$lib/registry";
import {notificationStore} from "./notification.svelte";
import {push} from "svelte-spa-router";
import type {APIResource} from "$api/github.com/Vilsol/klados/internal/cluster/index.js";
import type {KubeconfigIssues, ParkedContext} from "$api/github.com/Vilsol/klados/internal/services/models.js";

export type {KubeContext};
export {ConnectionStatus};

export type {KubeconfigIssues, MergeSummary, ParkedContext} from "$api/github.com/Vilsol/klados/internal/services/models.js";

export type ConnectionStatusType = "disconnected" | "connecting" | "connected" | "error";

export type ConnectionProblem = Problem;

const CONNECTING_POLL_MS = 2000;
// The longest that setTimeout takes: until something else ends it.
const UNTIL_DISMISSED_MS = 2 ** 31 - 1;

const statusToString: Record<number, ConnectionStatusType> = {
  [ConnectionStatus.StatusDisconnected]: "disconnected",
  [ConnectionStatus.StatusConnecting]: "connecting",
  [ConnectionStatus.StatusConnected]: "connected",
  [ConnectionStatus.StatusError]: "error",
};

function contextProblem(ctx: KubeContext): ConnectionProblem | null {
  return ctx.problem ?? null;
}

class ClusterStore {
  contexts = $state<KubeContext[]>([]);
  // False until the first ListContexts answered: a route cannot tell an id
  // from a stale reference before.
  contextsLoaded = $state(false);
  // Why the last ListContexts failed, while no list arrived yet.
  contextsError = $state<string | null>(null);
  // activeContext = the id of the cluster currently being viewed (set by routing components)
  activeContext = $state<string | null>(null);
  // The context whose place this window shows, and whether that waits for its
  // cluster and says so itself (ContextGate, ClusterPlace).
  place = $state<string | null>(null);
  waiting = $state(false);
  // Per-cluster namespace selection and list
  selectedNamespaces = $state<Record<string, string[]>>({});
  namespaces = $state<Record<string, string[]>>({});
  connectionStatus = $state<Record<string, ConnectionStatusType>>({});
  connectionProblem = $state<Record<string, ConnectionProblem | null>>({});
  isReadOnly = $state<boolean>(false);
  kindGVRMap = $state<Map<string, string>>(new Map());
  kubeconfigIssues = $state<KubeconfigIssues>({errors: []});
  // The cluster list's kubeconfig problems panel is open.
  issuesOpen = $state(false);

  private statusUnsubs: Array<() => void> = [];
  private metaUnsubs: Array<() => void> = [];
  private kubeconfigsUnsub: (() => void) | null = null;
  private openUnsub: (() => void) | null = null;
  private noticeUnsub: (() => void) | null = null;
  private forwardsUnsub: (() => void) | null = null;
  // Live watch on the active context's namespaces so the header dropdown
  // reflects namespaces added/removed out-of-band (kubectl, other tools).
  private liveNs: LiveNamespaces | null = null;
  // Whether a connected context may become the viewed one by itself (the
  // startup reconnect). Off once the viewed context has left the list: the
  // app then never moves to another cluster, a same-named twin perhaps, on
  // its own; the user picks.
  private autoRestore = true;
  // A pop-out window: it lists contexts for its labels but never views,
  // activates or records one (that is the main window's session).
  private popout = false;
  // Bumped when a loadContexts call has finished, its tail included, and the
  // calls still running: a settled marker for checks that wait for the store
  // to stop moving.
  settled = $state(0);
  loading = $state(0);
  // The context that the server was asked last to activate, and the calls that
  // have it follow activeContext, one at a time: two under way could arrive in
  // the other order.
  private activated: string | null = null;
  private activating: Promise<void> | null = null;
  // How many statuses each context told of itself. One that came while a list
  // was asked for is newer than what the list says.
  private told: Record<string, number> = {};
  private readonly lists = new Order();
  private readonly issues = new Order();
  private readonly configs = new Order();
  private savingReadOnly: Promise<void> = Promise.resolve();
  // The contexts that are being disconnected, which may take a while (their
  // helper pods go first). One that is connected again meanwhile is not left.
  private readonly leaving = new Map<string, Promise<void>>();
  // What was said last of the credentials of a context that is connected for
  // its port-forwards alone.
  private readonly logins = new Map<string, {message: string; toast: string}>();
  private connectingTimer: ReturnType<typeof setTimeout> | undefined;

  /** The listed context with this id. */
  byId(id: string | null | undefined): KubeContext | undefined {
    return id ? this.contexts.find((c) => c.id === id) : undefined;
  }

  /** How the UI names a context: its display name, never its id. */
  label(id: string | null | undefined): string {
    return contextLabel(this.byId(id));
  }

  /**
   * Where something goes that says no namespace: the one chosen in the header, if that is one, or
   * else the context's own, as for kubectl. The native client has the same (App.namespaceNow).
   */
  homeNamespace(id: string): string {
    const chosen = this.getSelectedNamespaces(id);
    return (chosen.length === 1 && chosen[0]) || this.byId(id)?.namespace || "default";
  }

  /** What a context reference from a URL or stored state means. */
  match(ref: string): ContextRefMatch<KubeContext> {
    return matchContextRef(this.contexts, ref);
  }

  /** The id a reference stored before ids means now, else the reference. */
  migrateRef(ref: string): string {
    return migrateContextRef(this.contexts, ref);
  }

  /** Opens the cluster list's kubeconfig problems panel. */
  showIssues() {
    this.issuesOpen = true;
    void push("/");
  }

  /** The held parked settings that make the context read-only, if any. */
  heldReadOnly(id: string | null | undefined): ParkedContext | undefined {
    const name = this.byId(id)?.name;
    return this.kubeconfigIssues.parked?.find((p) => p.name === name && p.readOnly);
  }

  /** False on a read-only cluster. What its RBAC lets the user do is Rights' to say. */
  canMutate(): boolean {
    if (preferencesStore.prefs.readOnly || this.isReadOnly) {
      return false;
    }
    // Until the viewed context's own prefs arrive, its read-only setting is
    // unknown: never act on the previous context's.
    if (this.activeContext && preferencesStore.forContext !== this.activeContext) {
      return false;
    }
    return true;
  }

  async setReadOnly(enabled: boolean) {
    this.isReadOnly = enabled;
    this.configs.ask()();
    // One after the other, so that the last click holds.
    this.savingReadOnly = this.savingReadOnly
      .then(() => SetReadOnly(enabled))
      .catch((e) => {
        log.error("Failed to save read-only state", {error: String(e)});
      });
    await this.savingReadOnly;
  }

  setDiscoveryResources(resources: APIResource[]): void {
    this.kindGVRMap = buildKindGVRMap(resources);
    descriptorRegistry.updateDiscovery(resources);
  }

  resolveOwnerGVR(apiVersion: string, kind: string): string | undefined {
    return resolveGVR(this.kindGVRMap, apiVersion, kind);
  }

  /**
   * Set the currently-viewed cluster context. Drives the monitoring lifecycle:
   * deactivates the previously-active cluster, activates the new one, and
   * persists the selection. Called by route components on mount.
   */
  async setActiveContext(ctxName: string | null) {
    if (this.activeContext === ctxName) return;
    this.activeContext = ctxName;
    if (ctxName) {
      // A context picked (by a route) ends the hold after a removal.
      this.autoRestore = !this.popout;
      this.opened(ctxName);
    }
    await this.activate();
    if (this.activeContext !== ctxName) {
      return;
    }
    if (ctxName) {
      this.startNamespaceWatch(ctxName);
    } else {
      this.stopNamespaceWatch();
    }
    try {
      await SetLastActiveContext(ctxName ?? "");
    } catch (e) {
      log.debug("SetLastActiveContext failed", {error: String(e)});
    }
  }

  /** The context is not there for its port-forwards alone any more. */
  private opened(id: string) {
    const ctx = this.byId(id);
    if (ctx?.forForwards) {
      ctx.forForwards = false;
      this.tellLogin(id);
    }
  }

  private setProblem(id: string, problem: ConnectionProblem | null) {
    this.connectionProblem[id] = problem;
    this.tellLogin(id);
  }

  /**
   * A cluster that klados connected by itself, for its port-forwards, may open a
   * login in the browser: says which one and why, for as long as it is so.
   */
  private tellLogin(id: string) {
    const problem = this.connectionProblem[id];
    const asks = !this.popout && this.byId(id)?.forForwards && problem?.kind === "credentials";
    const message = asks ? problem.message : "";
    const told = this.logins.get(id);
    if ((told?.message ?? "") === message) {
      return;
    }
    if (told) {
      notificationStore.dismiss(told.toast);
      this.logins.delete(id);
    }
    if (message) {
      const toast = notificationStore.push(
        `${this.label(id)}: ${message}. Klados connects to it for the port-forwards that you left running; a login may be open in the browser.`,
        "warning",
        {
          duration: UNTIL_DISMISSED_MS,
          actions: [
            {label: "Open", onClick: () => void push(paths.cluster(id))},
            {label: "Disconnect", onClick: () => void this.disconnect(id)},
          ],
        },
      );
      this.logins.set(id, {message, toast});
    }
  }

  /** Has the server activate the viewed context, and no other. */
  private activate(): Promise<void> {
    this.activating ??= this.activateViewed().finally(() => {
      this.activating = null;
    });
    return this.activating;
  }

  private activateAgain() {
    if (this.activated === this.activeContext) {
      this.activated = null;
    }
    void this.activate();
  }

  private async activateViewed() {
    while (this.activated !== this.activeContext) {
      const [left, entered] = this.activated ? [this.activated, null] : [null, this.activeContext];
      this.activated = entered;
      try {
        await (left ? Deactivate(left) : entered && Activate(entered));
      } catch (e) {
        // Activating is tried again once the context is connected.
        log.warn(left ? "Deactivate failed" : "Activate failed", {ctxName: left ?? entered, error: String(e)});
      }
    }
  }

  /** Namespace list for the given context (falls back to empty array) */
  getNamespaces(ctxName: string): string[] {
    return this.namespaces[ctxName] ?? [];
  }

  /** Selected namespaces for the given context (empty = all namespaces) */
  getSelectedNamespaces(ctxName: string): string[] {
    return this.selectedNamespaces[ctxName] ?? [];
  }

  async loadKubeconfigIssues() {
    const newest = this.issues.ask();
    try {
      const issues = await ListKubeconfigIssues();
      if (newest()) {
        this.kubeconfigIssues = issues;
      }
    } catch (e) {
      log.warn("ListKubeconfigIssues failed", {error: String(e)});
    }
  }

  async dismissTLSNotice() {
    try {
      await DismissTLSNotice();
    } catch (e) {
      notificationStore.error("Klados will say this again: config.json was not written", serverMessage(e));
    }
    await this.loadKubeconfigIssues();
  }

  /** Makes this window a pop-out: no context ever becomes the viewed one by itself. */
  enterPopout() {
    this.popout = true;
    this.autoRestore = false;
  }

  async loadContexts() {
    this.loading++;
    try {
      await this.loadContextsOnce();
    } finally {
      this.loading--;
      this.settled++;
    }
  }

  private async loadContextsOnce() {
    if (!this.noticeUnsub) {
      // Kept settings that merged into a context with nobody choosing:
      // the main window says so, with the way to the kubeconfig problems.
      this.noticeUnsub = Events.On("app:notice", (wailsEvent: unknown) => {
        const data = (wailsEvent as {data?: {kind?: string; message?: string}})?.data;
        if (this.popout || data?.kind !== "parked" || !data.message) {
          return;
        }
        void this.loadKubeconfigIssues();
        notificationStore.push(data.message, "info", {
          actions: [{label: "Kubeconfig problems", onClick: () => this.showIssues()}],
        });
      });
    }
    if (!this.forwardsUnsub) {
      // Klados is about to connect these for their port-forwards alone, as it
      // took over from another one. At its start the list says so.
      this.forwardsUnsub = Events.On("app:forwards", (wailsEvent: {data?: string[]}) => {
        for (const ctx of this.contexts) {
          if (wailsEvent.data?.includes(ctx.id)) {
            ctx.forForwards = true;
          }
        }
      });
    }
    if (!this.kubeconfigsUnsub) {
      this.kubeconfigsUnsub = Events.On("kubeconfigs:updated", () => {
        this.loadContexts();
      });
    }
    if (!this.openUnsub) {
      this.openUnsub = Events.On("events:open", () => {
        // Whatever was said before is not known here.
        this.activateAgain();
        void this.loadContexts();
      });
    }
    void this.loadKubeconfigIssues();
    try {
      let result: KubeContext[] | null;
      const told = {...this.told};
      const newest = this.lists.ask();
      try {
        result = await ListContexts();
      } catch (e) {
        if (!this.contextsLoaded) {
          this.contextsError = serverMessage(e);
        }
        throw e;
      }
      if (!newest()) {
        return;
      }
      this.contexts = result ?? [];
      this.contextsLoaded = true;
      this.contextsError = null;

      for (const u of this.statusUnsubs) {
        u();
      }
      this.statusUnsubs = [];
      for (const u of this.metaUnsubs) {
        u();
      }
      this.metaUnsubs = [];

      for (const ctx of this.contexts) {
        const id = ctx.id;
        this.applyListed(ctx, told);
        const unsub = Events.On(`status:${id}:connection`, (wailsEvent: unknown) => {
          const status = ((wailsEvent as {data?: unknown})?.data ?? wailsEvent) as string;
          this.told[id] = (this.told[id] ?? 0) + 1;
          this.applyStatus(id, (status as ConnectionStatusType) ?? "disconnected");
          if (status === "disconnected") {
            void this.refreshStatuses(); // which says whether the user did that
          }
          if (status === "connected" && !this.activeContext && this.autoRestore && !this.byId(id)?.forForwards) {
            void this.restoreContext(id);
          }
        });
        this.statusUnsubs.push(unsub);
        const problemUnsub = Events.On(`status:${id}:problem`, (wailsEvent: unknown) => {
          this.told[id] = (this.told[id] ?? 0) + 1;
          this.setProblem(id, (wailsEvent as {data?: ConnectionProblem | null})?.data ?? null);
        });
        this.statusUnsubs.push(problemUnsub);
        const metaUnsub = Events.On(`metadata:${id}:cluster`, () => {
          this.loadContexts();
        });
        this.metaUnsubs.push(metaUnsub);
        this.metaUnsubs.push(
          Events.On(`cluster:${id}:deactivated`, () => {
            // By another browser: the server keeps one state for all of them.
            if (this.activeContext === id) {
              this.activateAgain();
            }
          }),
        );
      }

      for (const id of Object.keys(this.connectionStatus)) {
        if (!this.byId(id)) {
          delete this.connectionStatus[id];
          delete this.connectionProblem[id];
          this.tellLogin(id);
        }
      }
      this.followConnecting();

      // Load read-only state from persisted config
      const newestConfig = this.configs.ask();
      try {
        const cfg = await GetConfig();
        if (newestConfig()) {
          this.isReadOnly = cfg?.readOnly ?? false;
        }
      } catch (e) {
        log.warn("Failed to load persisted config", {error: String(e)});
      }

      // A context that left the list (its file changed or went away) is no
      // longer the one being viewed; its route shows that it is gone.
      if (this.activeContext && !this.byId(this.activeContext)) {
        this.autoRestore = false;
        await this.setActiveContext(null);
      }

      const connected = this.contexts.find((c) => !c.forForwards && (statusToString[c.status] ?? "disconnected") === "connected");
      const active = this.activeContext;
      if (connected && !active && this.autoRestore) {
        await this.restoreContext(connected.id);
      } else if (active) {
        // activeContext already set by routing (e.g. page refresh) — still load namespaces
        await this.restoreNamespace(active);
        if (this.activeContext === active) {
          this.startNamespaceWatch(active);
        }
      }
    } catch (e) {
      log.error("Failed to load contexts", {error: String(e)});
    }
  }

  private async restoreContext(ctxName: string) {
    await this.setActiveContext(ctxName);
    await this.restoreNamespace(ctxName);
    if (this.activeContext === ctxName) {
      this.startNamespaceWatch(ctxName);
    }
  }

  /** Selects the namespace saved for the context, unless the user has picked by now. */
  private async restoreNamespace(ctxName: string) {
    try {
      const saved = await GetActiveNamespace(ctxName);
      if (saved && !this.selectedNamespaces[ctxName]) {
        this.selectedNamespaces[ctxName] = [saved];
      }
    } catch (e) {
      log.debug("Could not restore saved namespace", {error: String(e)});
    }
  }

  /**
   * Connects the context, or has the server try an unreachable one again now.
   * Connect answers before the cluster does; the status follows.
   */
  async connect(ctxName: string) {
    const left = this.leaving.get(ctxName);
    if (left) {
      this.leaving.delete(ctxName);
      await left;
    }
    this.opened(ctxName);
    await this.tryConnect(ctxName, Connect);
  }

  /**
   * Connects the context because the user goes to a place in it, on the page or in
   * a panel: once, and not one that they disconnected. Nothing else is a reason to
   * connect by itself, as it may ask the user for a login. The server has the last
   * word (services.ClusterService.Visit), for all windows.
   */
  async visit(id: string) {
    const ctx = this.byId(id);
    if (ctx && !ctx.byHand && (this.connectionStatus[id] ?? "disconnected") === "disconnected") {
      await this.tryConnect(id, Visit);
    }
  }

  private async tryConnect(ctxName: string, ask: (id: string) => Promise<unknown>) {
    const none = this.connectionProblem[ctxName]?.kind === "kubeconfig";
    if (none || (this.connectionStatus[ctxName] ?? "disconnected") === "disconnected") {
      this.connectionStatus[ctxName] = "connecting";
      this.setProblem(ctxName, null);
    }
    try {
      await ask(ctxName);
    } catch (e) {
      log.error("Cluster connect failed", {ctxName, error: String(e)});
      this.connectionStatus[ctxName] = "error";
      this.connectionProblem[ctxName] = {kind: "kubeconfig", message: serverMessage(e)};
      return;
    }
    await this.refreshStatuses();
  }

  private applyStatus(id: string, status: ConnectionStatusType) {
    const prev = this.connectionStatus[id];
    this.connectionStatus[id] = status;
    this.followConnecting();
    if (status === "connected" && this.activeContext === id && prev !== "connected") {
      // The page's own Activate did nothing if it overtook the Connect, or was
      // for a connection that has been replaced.
      this.activateAgain();
      // Recovered or replaced connection: namespaces may have changed and
      // the old watch is gone — restart it unconditionally.
      this.startNamespaceWatch(id, true);
    }
  }

  /** Takes the status of a listed context, unless it told a newer one since told was taken. */
  private applyListed(ctx: KubeContext, told: Record<string, number>) {
    if (this.told[ctx.id] !== told[ctx.id]) {
      return;
    }
    const listed = this.byId(ctx.id);
    if (listed) {
      listed.byHand = ctx.byHand;
    }
    this.setProblem(ctx.id, contextProblem(ctx));
    const status = statusToString[ctx.status] ?? "disconnected";
    if (this.connectionStatus[ctx.id] !== status) {
      this.applyStatus(ctx.id, status);
    }
  }

  private async refreshStatuses() {
    const told = {...this.told};
    try {
      for (const ctx of (await ListContexts()) ?? []) {
        if (this.byId(ctx.id)) {
          this.applyListed(ctx, told);
        }
      }
    } catch (e) {
      log.debug("Reading the connection statuses failed", {error: String(e)});
    }
    this.followConnecting();
  }

  // Connecting ends within seconds, by an event that can fall into the gap
  // between a list and its subscriptions; read the statuses until it has.
  private followConnecting() {
    if (this.connectingTimer || !Object.values(this.connectionStatus).includes("connecting")) {
      return;
    }
    this.connectingTimer = setTimeout(() => {
      this.connectingTimer = undefined;
      void this.refreshStatuses();
    }, CONNECTING_POLL_MS);
  }

  async disconnect(ctxName: string) {
    const told = this.told[ctxName];
    let failed = false;
    const done = Disconnect(ctxName).catch((e: unknown) => {
      failed = true;
      log.error("Failed to disconnect", {error: String(e)});
    });
    this.leaving.set(ctxName, done);
    await done;
    if (!this.leaving.delete(ctxName) || failed) {
      return;
    }
    if (this.told[ctxName] === told) {
      this.connectionStatus[ctxName] = "disconnected";
      this.setProblem(ctxName, null);
    }
    const ctx = this.byId(ctxName);
    if (ctx) {
      ctx.byHand = true;
    }
    log.info("Cluster disconnected", {ctxName});
    delete this.namespaces[ctxName];
    delete this.selectedNamespaces[ctxName];
    // Whoever is at a place in it stays there, which says so.
    if (this.activeContext === ctxName && this.place !== ctxName) {
      const other = Object.entries(this.connectionStatus).find(([name, s]) => name !== ctxName && s === "connected" && !this.byId(name)?.forForwards);
      await this.setActiveContext(other ? other[0] : null);
    }
  }

  async loadNamespaces(ctxName: string) {
    try {
      const result = await ListNamespaces(ctxName);
      this.namespaces[ctxName] = result ?? [];
    } catch (e) {
      log.error("Failed to load namespaces", {error: String(e)});
    }
  }

  /**
   * Keep the namespace list for ctxName live through a namespace view on the
   * realtime Session. Idempotent for the already-watched context.
   */
  private startNamespaceWatch(ctxName: string, force = false) {
    if (!force && this.liveNs?.context === ctxName) return;
    this.stopNamespaceWatch();
    this.liveNs = new LiveNamespaces(realtimeClient(), ctxName, (names) => {
      this.namespaces[ctxName] = names;
    });
  }

  private stopNamespaceWatch() {
    this.liveNs?.close();
    this.liveNs = null;
  }

  async createNamespace(ctxName: string, name: string) {
    await CreateNamespace(ctxName, name);
    await this.loadNamespaces(ctxName);
  }

  async deleteNamespace(ctxName: string, name: string) {
    await DeleteNamespace(ctxName, name);
    this.namespaces[ctxName] = (this.namespaces[ctxName] ?? []).filter((n) => n !== name);
    this.selectedNamespaces[ctxName] = (this.selectedNamespaces[ctxName] ?? []).filter((n) => n !== name);
  }

  async setNamespaces(ctxName: string, namespaces: string[]) {
    this.selectedNamespaces[ctxName] = namespaces;
    const persist = namespaces.length === 1 ? namespaces[0] : "";
    try {
      await SwitchNamespace(ctxName, persist);
    } catch (e) {
      log.error("Failed to switch namespace", {error: String(e)});
    }
  }
}

export const clusterStore = new ClusterStore();
