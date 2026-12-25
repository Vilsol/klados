import Alone from "$lib/components/Alone.svelte";
import {Events} from "@wailsio/runtime";
import {type Component, mount, unmount} from "svelte";
import {
  GetPluginDetailTabs,
  GetPluginCommands,
  GetPluginOverviewFields,
  GetPluginListColumns,
  GetPluginContextMenuItems,
  GetPluginHeaderWidgets,
  GetPluginStatusBarWidgets,
  InvokeCommand,
  ListPlugins,
} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
import {getLogger} from "$lib/logger";

const log = getLogger("plugins");
// biome-ignore lint/style/noExportedImports: re-exported for consumers
import type {PermsSummary, ResourcePerm} from "$api/github.com/Vilsol/klados/internal/plugin/models.js";
import type {
  CommandEntry,
  ContextMenuEntry,
  DetailTabEntry,
  HeaderWidgetEntry,
  ListColumnEntry,
  OverviewFieldEntry,
  StatusBarEntry,
} from "$api/github.com/Vilsol/klados/internal/plugin/models.js";
import {forgetPlugin, loadPluginComponent} from "$lib/plugins/loader.js";
import {notificationStore} from "$lib/stores/notification.svelte.js";
import {streamingStore} from "$lib/stores/streaming.svelte.js";
import {clusterStore} from "$lib/stores/cluster.svelte.js";
import {createPluginContext} from "$lib/plugins/context.js";
import type {PluginManifest} from "$lib/plugins/types/manifest.js";
import type {PluginContext} from "$lib/plugins/types/context.js";
import {type TemplateEntry, templateEntries, type TemplateSlot} from "$lib/plugins/template-entry";
import {ListResources, GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import {serverMessage} from "$lib/utils/errors";
import {Order} from "$lib/utils/order";
import {descriptorRegistry} from "$lib/registry/index";

export type {PermsSummary, ResourcePerm};

export interface RegisteredDetailTab {
  pluginName: string;
  gvr: string;
  id: string;
  label: string;
  component: string;
  perms: PermsSummary;
}

export interface RegisteredCommand {
  pluginName: string;
  id: string;
  label: string;
  icon?: string;
  component?: string;
  perms: PermsSummary;
  /** Runs the command on the context given: the caller pins it when its UI opens. */
  action: (context: string) => void;
}

export interface RegisteredOverviewField {
  pluginName: string;
  gvr: string;
  id: string;
  label: string;
  component: string;
}

export interface RegisteredListColumn {
  pluginName: string;
  gvr: string;
  id: string;
  /** The column's cell id on the server, `<pluginName>/<id>`; inputs are `<columnId>:<name>`. */
  columnId: string;
  label: string;
  component: string;
  expr: string;
  sortExpr?: string;
  inputs: Record<string, string>;
  needsObject: boolean;
  width?: number;
}

export interface RegisteredContextMenuItem {
  pluginName: string;
  gvr: string;
  id: string;
  label: string;
  component: string;
}

export interface RegisteredHeaderWidget {
  pluginName: string;
  id: string;
  component: string;
}

export interface RegisteredStatusBarWidget {
  pluginName: string;
  id: string;
  component: string;
}

class SlotRegistry {
  detailTabs = $state<RegisteredDetailTab[]>([]);
  commands = $state<RegisteredCommand[]>([]);
  overviewFields = $state<RegisteredOverviewField[]>([]);
  listColumns = $state<RegisteredListColumn[]>([]);
  contextMenuItems = $state<RegisteredContextMenuItem[]>([]);
  headerWidgets = $state<RegisteredHeaderWidget[]>([]);
  statusBarWidgets = $state<RegisteredStatusBarWidget[]>([]);
  perms = $state<Record<string, PermsSummary>>({});
  /** The templates of every slot. They stay while their plugin is loaded anew, as its open panels do. */
  templates = $state.raw<TemplateEntry[]>([]);
  /** The status of each installed plugin, with its error; undefined until they are known. */
  statuses = $state.raw<Record<string, {status: string; error?: string}> | undefined>(undefined);
  readonly #contexts = new Map<string, Readonly<PluginContext>>();
  readonly #lists = new Order();
  readonly #slots = new Order();

  getDetailTabs(gvr: string): RegisteredDetailTab[] {
    return this.detailTabs.filter((t) => t.gvr === gvr);
  }

  getCommands(): RegisteredCommand[] {
    return this.commands;
  }

  getOverviewFields(gvr: string): RegisteredOverviewField[] {
    return this.overviewFields.filter((f) => f.gvr === gvr);
  }

  getListColumns(gvr: string): RegisteredListColumn[] {
    return this.listColumns.filter((c) => c.gvr === gvr);
  }

  getContextMenuItems(gvr: string): RegisteredContextMenuItem[] {
    return this.contextMenuItems.filter((c) => c.gvr === gvr);
  }

  /** The templates of a slot, those for a kind when one is given. */
  getTemplates(slot: TemplateSlot, gvr?: string): TemplateEntry[] {
    return this.templates.filter((t) => t.slot === slot && (gvr === undefined || t.gvr === gvr || t.gvr === "*"));
  }

  getHeaderWidgets(): RegisteredHeaderWidget[] {
    return this.headerWidgets;
  }

  getStatusBarWidgets(): RegisteredStatusBarWidget[] {
    return this.statusBarWidgets;
  }

  /** The plugin's context for a cluster, shared by every slot of that plugin there. */
  pluginContext(pluginName: string, context: string): Readonly<PluginContext> {
    const namespace = clusterStore.getSelectedNamespaces(context)[0] ?? "";
    const perms = this.perms[pluginName] ?? {};
    const key = `${pluginName}\0${context}\0${namespace}`;
    let ctx = this.#contexts.get(key);
    if (!ctx) {
      ctx = buildPluginContext(pluginName, perms, context, namespace);
      this.#contexts.set(key, ctx);
    }
    return ctx;
  }

  registerCommand(cmd: RegisteredCommand): void {
    this.commands = [...this.commands, cmd];
  }

  unregisterPlugin(pluginName: string): void {
    this.detailTabs = this.detailTabs.filter((t) => t.pluginName !== pluginName);
    this.commands = this.commands.filter((c) => c.pluginName !== pluginName);
    this.overviewFields = this.overviewFields.filter((f) => f.pluginName !== pluginName);
    this.listColumns = this.listColumns.filter((c) => c.pluginName !== pluginName);
    this.contextMenuItems = this.contextMenuItems.filter((c) => c.pluginName !== pluginName);
    this.headerWidgets = this.headerWidgets.filter((w) => w.pluginName !== pluginName);
    this.statusBarWidgets = this.statusBarWidgets.filter((w) => w.pluginName !== pluginName);
    this.#contexts.clear();
    closeCommands(pluginName);
  }

  async loadPlugins(): Promise<void> {
    const newest = this.#lists.ask();
    try {
      const plugins = await ListPlugins();
      if (!newest()) {
        return;
      }
      this.templates = templateEntries(plugins);
      this.statuses = Object.fromEntries(plugins.map((p) => [p.name, {status: p.status, error: p.error}]));
      this.perms = Object.fromEntries(plugins.map((p): [string, PermsSummary] => [p.name, p.permissions ?? {}]));
      this.#contexts.clear();
    } catch {
      // Contexts fall back to no permissions.
    }
  }

  async initFromBackend(): Promise<void> {
    const plugins = this.loadPlugins();
    const newest = this.#slots.ask();
    try {
      const [tabs, cmds, overviewFields, listColumns, contextMenuItems, headerWidgets, statusBarWidgets]: [
        DetailTabEntry[],
        CommandEntry[],
        OverviewFieldEntry[],
        ListColumnEntry[],
        ContextMenuEntry[],
        HeaderWidgetEntry[],
        StatusBarEntry[],
      ] = await Promise.all([
        GetPluginDetailTabs(),
        GetPluginCommands(),
        GetPluginOverviewFields(""),
        GetPluginListColumns(""),
        GetPluginContextMenuItems(""),
        GetPluginHeaderWidgets(),
        GetPluginStatusBarWidgets(),
      ]);
      if (!newest()) {
        return;
      }
      this.detailTabs = (tabs ?? []).map((t) => ({
        pluginName: t.pluginName ?? "",
        gvr: t.gvr ?? "",
        id: t.id ?? "",
        label: t.label ?? "",
        component: t.component ?? "",
        perms: t.perms ?? {},
      }));
      this.commands = (cmds ?? []).map((c) => ({
        pluginName: c.pluginName ?? "",
        id: c.id ?? "",
        label: c.label ?? "",
        icon: c.icon ?? undefined,
        component: c.component ?? undefined,
        perms: c.perms ?? {},
        action: c.component
          ? (context: string) => {
              invokeComponentCommand(c.pluginName ?? "", c.component as string, c.perms ?? {}, getBasePluginURL(), context).catch((e) =>
                notificationStore.error(`Plugin "${c.pluginName}" failed`, serverMessage(e)),
              );
            }
          : (context: string) => {
              const pluginName = c.pluginName ?? "";
              const id = c.id ?? "";
              log.info("Calling InvokeCommand", {pluginName, id, context});
              InvokeCommand(context, pluginName, id)
                .then(() => log.info("InvokeCommand resolved ok"))
                .catch((e) => {
                  log.error("InvokeCommand rejected", {error: String(e)});
                  notificationStore.error(`Plugin "${pluginName}" failed`, serverMessage(e));
                });
            },
      }));
      this.overviewFields = (overviewFields ?? []).map((f) => ({
        pluginName: f.pluginName ?? "",
        gvr: f.gvr ?? "",
        id: f.id ?? "",
        label: f.label ?? "",
        component: f.component ?? "",
      }));
      this.listColumns = (listColumns ?? []).map((c) => ({
        pluginName: c.pluginName ?? "",
        gvr: c.gvr ?? "",
        id: c.id ?? "",
        columnId: c.columnId ?? "",
        label: c.label ?? "",
        component: c.component ?? "",
        expr: c.expr ?? "",
        sortExpr: c.sortExpr || undefined,
        inputs: c.inputs ?? {},
        needsObject: c.needsObject ?? false,
        width: c.width || undefined,
      }));
      this.contextMenuItems = (contextMenuItems ?? []).map((c) => ({
        pluginName: c.pluginName ?? "",
        gvr: c.gvr ?? "",
        id: c.id ?? "",
        label: c.label ?? "",
        component: c.component ?? "",
      }));
      this.headerWidgets = (headerWidgets ?? []).map((w) => ({
        pluginName: w.pluginName ?? "",
        id: w.id ?? "",
        component: w.component ?? "",
      }));
      this.statusBarWidgets = (statusBarWidgets ?? []).map((w) => ({
        pluginName: w.pluginName ?? "",
        id: w.id ?? "",
        component: w.component ?? "",
      }));
    } catch {
      // No plugins loaded or backend unavailable — non-fatal
    }
    await plugins;
  }
}

export const slotRegistry = new SlotRegistry();

function getBasePluginURL(): string | null {
  return streamingStore.config ? streamingStore.pluginsBaseUrl() : null;
}

async function invokeComponentCommand(pluginName: string, component: string, perms: PermsSummary, basePluginURL: string | null, context: string) {
  if (!basePluginURL) {
    return;
  }
  const cmp = await loadPluginComponent(pluginName, component, basePluginURL);
  if (!cmp) {
    return;
  }
  const ctx = buildPluginContext(pluginName, perms, context, clusterStore.getSelectedNamespaces(context)[0] ?? "");
  closeCommands(pluginName, component);
  const mounted = mount(Alone, {
    target: document.body,
    props: {name: `what the plugin ${pluginName} opened`, component: cmp as Component<Record<string, unknown>>, given: {ctx}, onclose: () => closeCommands(pluginName, component)},
  });
  opened.push({pluginName, component, mounted});
}

// The components that commands opened. No component can say that it is done, so
// one stays until its command runs again or its plugin goes.
let opened: {pluginName: string; component: string; mounted: Record<string, unknown>}[] = [];

function closeCommands(pluginName: string, component?: string) {
  const closing = opened.filter((o) => o.pluginName === pluginName && (component === undefined || o.component === component));
  opened = opened.filter((o) => !closing.includes(o));
  for (const o of closing) {
    unmount(o.mounted);
  }
}

function buildPluginContext(pluginName: string, perms: PermsSummary, ctx: string, namespace: string) {
  const manifest = {
    schemaVersion: 1 as const,
    name: pluginName,
    version: "",
    displayName: "",
    minHostVersion: "",
    permissions: {
      resources: perms.resources?.map((p) => ({...p, verbs: p.verbs as string[]})),
      logs: perms.logs || undefined,
      exec: perms.exec || undefined,
      storage: perms.storage || undefined,
      events: perms.events || undefined,
    },
  };
  return createPluginContext(manifest as unknown as PluginManifest, {
    contextId: ctx,
    clusterVersion: "",
    namespace,
    listResources: (g, n) => ListResources(ctx, g, n ?? ""),
    getResource: (g, n, name) => GetResource(ctx, g, n, name),
  });
}

/** Has the registries follow the plugins of the server. For the app's start: the page of the preview draws without one. */
export function followPlugins(): void {
  let told = false;
  const read = async () => {
    await slotRegistry.initFromBackend();
    if (told || !slotRegistry.statuses) {
      return;
    }
    told = true;
    const waiting = Object.values(slotRegistry.statuses).filter((s) => s.status === "asks").length;
    if (waiting > 0) {
      notificationStore.push(`${waiting === 1 ? "A plugin is" : `${waiting} plugins are`} off until you agree to what ${waiting === 1 ? "it" : "they"} may do: see Plugins`, "warning");
    }
  };
  // What was said before the server listened to this window, or while it was gone, is lost.
  for (const topic of ["plugins:loaded", "events:open"]) {
    Events.On(topic, () => {
      void read();
      void descriptorRegistry.reloadPlugins();
    });
  }

  Events.On("plugin:reloading", (wailsEvent: unknown) => {
    const ev = wailsEvent as {data?: {name?: string}; name?: string} | undefined;
    const name = ev?.data?.name ?? ev?.name;
    if (name) {
      forgetPlugin(name);
      slotRegistry.unregisterPlugin(name);
      notificationStore.push(`Reloading plugin "${name}"...`, "info");
    }
  });

  Events.On("plugin:loaded", (wailsEvent: unknown) => {
    const ev = wailsEvent as {data?: {name?: string}; name?: string} | undefined;
    const name = ev?.data?.name ?? ev?.name;
    slotRegistry.initFromBackend();
    if (name) {
      notificationStore.push(`Plugin "${name}" reloaded`, "success");
    }
  });

  Events.On("plugin:error", (wailsEvent: unknown) => {
    const ev = wailsEvent as {data?: {name?: string; error?: string}} | undefined;
    const data = ev?.data;
    const name = data?.name;
    const error = data?.error;
    slotRegistry.loadPlugins();
    if (name) {
      notificationStore.error(`Plugin "${name}" failed`, error);
    }
  });

  Events.On("plugin:asks", (wailsEvent: unknown) => {
    const name = (wailsEvent as {data?: {name?: string}} | undefined)?.data?.name;
    slotRegistry.loadPlugins();
    if (name) {
      notificationStore.push(`Plugin "${name}" is off until you agree to what it may do`, "warning");
    }
  });

  void read();
}
