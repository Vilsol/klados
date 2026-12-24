import {GetDescriptors} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import {GetPluginDescriptors} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
import {getLogger} from "$lib/logger";
import {Order} from "$lib/utils/order";
import type {APIResource} from "$api/github.com/Vilsol/klados/internal/cluster/index.js";
import type {Descriptor} from "$api/github.com/Vilsol/klados/internal/resource/index.js";
import {generateDescriptor} from "./generator";

const log = getLogger("registry");
const LOAD_RETRY_MS = 2000;
import {setRegistryLoaded} from "./loaded.svelte";

export type RenderType = "text" | "badge" | "age" | "progress" | "controlledBy" | "containers" | "plugin" | "template";

export type AlignType = "left" | "right" | "center";

export function defaultAlign(renderType: RenderType): AlignType {
  return renderType === "age" ? "right" : "left";
}

export interface ColumnDef {
  name: string;
  expr: string;
  renderType: RenderType;
  width?: number;
  align?: AlignType;
  hidden?: boolean;
}

export interface OverviewFieldDef {
  label: string;
  expr: string;
  renderType: RenderType;
  /** The plugin that put it there. */
  plugin?: string;
}

export interface ActionDef {
  name: string;
  label: string;
  disabledWhen?: string;
  disabledReason?: string;
}

export interface DescriptorDef {
  group: string;
  version: string;
  resource: string;
  kind: string;
  gvr: string;
  columns: ColumnDef[];
  overviewFields: OverviewFieldDef[];
  detailPanels: string[];
  actions: ActionDef[];
  clusterScoped?: boolean;
  /** klados makes its objects of others: nobody creates one. */
  isVirtual?: boolean;
  /** The plugin whose descriptor the columns are from, and whether the user has klados' own instead. */
  columnsOf?: {plugin: string; kladosInstead: boolean};
}

class DescriptorRegistry {
  private descriptors = new Map<string, DescriptorDef>();
  private readonly builtins = new Map<string, DescriptorDef>();
  private availableGVRs = new Set<string>();
  private discovery = new Map<string, APIResource>();
  private readonly pluginAnswers = new Order();

  async load() {
    try {
      const defs: (Descriptor | null)[] | null = await GetDescriptors();
      this.builtins.clear();
      for (const d of defs ?? []) {
        if (!d) {
          continue;
        }
        const gKey = d.group === "" ? "core" : d.group;
        const gvr = `${gKey}.${d.version}.${d.resource}`;
        this.builtins.set(gvr, {
          group: d.group ?? "",
          version: d.version ?? "",
          resource: d.resource ?? "",
          kind: d.kind ?? "",
          gvr,
          clusterScoped: d.clusterScoped ?? false,
          isVirtual: d.isVirtual,
          columns: (d.columns ?? []).map((c) => ({
            name: c.name ?? "",
            expr: c.expr ?? "",
            renderType: ((c.renderType ?? "text") as string) as RenderType,
            width: c.width ?? undefined,
            align: (c.align ?? undefined) as AlignType | undefined,
            hidden: c.hidden ?? undefined,
          })),
          overviewFields: (d.overviewFields ?? []).map((f) => ({
            label: f.label ?? "",
            expr: f.expr ?? "",
            renderType: ((f.renderType ?? "text") as string) as RenderType,
          })),
          detailPanels: d.detailPanels ?? [],
          actions: (d.actions ?? []).map((a) => ({
            name: a.name ?? "",
            label: a.label ?? "",
            disabledWhen: a.disabledWhen ?? undefined,
            disabledReason: a.disabledReason ?? undefined,
          })),
        });
      }
      await this.mergePluginDescriptors();
    } catch (e) {
      log.error("Failed to load descriptors", {error: String(e)});
      setTimeout(() => void this.load(), LOAD_RETRY_MS);
    } finally {
      setRegistryLoaded();
    }
  }

  // reloadPlugins resets to builtins then re-merges from GetPluginDescriptors().
  // Call this when the plugins:loaded event fires (hot-reload).
  async reloadPlugins() {
    await this.mergePluginDescriptors();
    setRegistryLoaded();
  }

  private async mergePluginDescriptors() {
    const newest = this.pluginAnswers.ask();
    const pluginDefs: (Descriptor | null)[] = await GetPluginDescriptors().catch((e: unknown) => {
      log.error("Failed to load plugin descriptors", {error: String(e)});
      return [];
    });
    if (!newest()) {
      return;
    }
    const descriptors = new Map(this.builtins);
    try {
      for (const d of pluginDefs ?? []) {
        if (!d) {
          continue;
        }
        const gKey = d.group === "" ? "core" : d.group;
        const gvr = `${gKey}.${d.version}.${d.resource}`;
        const columnsOf = d.columns?.length || d.kladosColumns ? {plugin: d.plugin ?? "", kladosInstead: d.kladosColumns ?? false} : undefined;
        const existing = descriptors.get(gvr);
        if (existing) {
          const pluginColumns: ColumnDef[] = (d.columns ?? []).map((c) => ({
            name: c.name ?? "",
            expr: c.expr ?? "",
            renderType: ((c.renderType ?? "text") as string) as RenderType,
            width: c.width ?? undefined,
            align: (c.align ?? undefined) as AlignType | undefined,
            hidden: c.hidden ?? undefined,
          }));
          const addedOverview: OverviewFieldDef[] = (d.overviewFields ?? []).map((f) => ({
            label: f.label ?? "",
            expr: f.expr ?? "",
            renderType: ((f.renderType ?? "text") as string) as RenderType,
            plugin: d.plugin,
          }));
          const panelSet = new Set(existing.detailPanels);
          for (const p of d.detailPanels ?? []) {
            panelSet.add(p);
          }
          const actionNameSet = new Set(existing.actions.map((a) => a.name));
          const mergedActions: ActionDef[] = [...existing.actions];
          for (const a of d.actions ?? []) {
            const mapped: ActionDef = {name: a.name ?? "", label: a.label ?? ""};
            if (!actionNameSet.has(mapped.name)) {
              mergedActions.push(mapped);
              actionNameSet.add(mapped.name);
            }
          }
          // Create a new object — never mutate builtins references.
          // Plugin columns replace built-in columns; panels/actions are additive.
          descriptors.set(gvr, {
            ...existing,
            columnsOf: columnsOf ?? existing.columnsOf,
            columns: pluginColumns.length > 0 ? pluginColumns : existing.columns,
            overviewFields: [...existing.overviewFields, ...addedOverview],
            detailPanels: [...panelSet],
            actions: mergedActions,
          });
        } else {
          descriptors.set(gvr, {
            group: d.group ?? "",
            version: d.version ?? "",
            resource: d.resource ?? "",
            kind: d.kind ?? "",
            gvr,
            columnsOf,
            clusterScoped: d.clusterScoped ?? false,
            columns: (d.columns ?? []).map((c) => ({
              name: c.name ?? "",
              expr: c.expr ?? "",
              renderType: ((c.renderType ?? "text") as string) as RenderType,
              width: c.width ?? undefined,
              align: (c.align ?? undefined) as AlignType | undefined,
              hidden: c.hidden ?? undefined,
            })),
            overviewFields: (d.overviewFields ?? []).map((f) => ({
              label: f.label ?? "",
              expr: f.expr ?? "",
              renderType: ((f.renderType ?? "text") as string) as RenderType,
              plugin: d.plugin,
            })),
            detailPanels: d.detailPanels ?? [],
            actions: (d.actions ?? []).map((a) => ({
              name: a.name ?? "",
              label: a.label ?? "",
              disabledWhen: a.disabledWhen ?? undefined,
              disabledReason: a.disabledReason ?? undefined,
            })),
          });
        }
      }
    } catch (e) {
      log.error("Failed to load plugin descriptors", {error: String(e)});
    }
    this.descriptors = descriptors;
  }

  /** klados' own columns for a kind that has none, and no Namespace column where there are no namespaces. */
  private withOwnColumns(d: DescriptorDef): DescriptorDef {
    const known = this.discovery.get(d.gvr);
    const clusterScoped = known ? !known.namespaced : (d.clusterScoped ?? false);
    const columns = d.columns.length > 0 ? d.columns : (this.fromDiscovery(d.gvr) ?? this.fallback(d.gvr)).columns;
    return {...d, clusterScoped, columns: clusterScoped ? columns.filter((c) => c.name !== "Namespace") : columns};
  }

  private withControlledBy(d: DescriptorDef): DescriptorDef {
    if (d.columns.some((c) => c.name === "Controlled By")) {
      return d;
    }
    const insertBefore = d.columns.findIndex((c) => c.renderType === "age");
    const col: ColumnDef = {name: "Controlled By", expr: "metadata.ownerReferences", renderType: "controlledBy"};
    const columns = insertBefore >= 0 ? [...d.columns.slice(0, insertBefore), col, ...d.columns.slice(insertBefore)] : [...d.columns, col];
    return {...d, columns};
  }

  // Discovery reflects the active context only. On context switch this map
  // is fully replaced via `cluster.setDiscoveryResources`.
  updateDiscovery(resources: APIResource[]): void {
    this.discovery = new Map(resources.map((r) => [r.gvr, r]));
  }

  registerVirtual(gvr: string, descriptor: DescriptorDef): void {
    this.descriptors.set(gvr, descriptor);
  }

  get(gvr: string): DescriptorDef {
    const own = this.descriptors.get(gvr);
    const d = own?.columnsOf && !this.builtins.has(gvr) ? this.withOwnColumns(own) : (own ?? this.fromDiscovery(gvr) ?? this.fallback(gvr));
    return this.withControlledBy(d);
  }

  private fromDiscovery(gvr: string): DescriptorDef | undefined {
    const r = this.discovery.get(gvr);
    if (!r) return undefined;
    const d = generateDescriptor(r);
    return {
      group: d.group ?? "",
      version: d.version ?? "",
      resource: d.resource ?? "",
      kind: d.kind ?? "",
      gvr,
      clusterScoped: d.clusterScoped ?? false,
      columns: (d.columns ?? []).map((c) => ({
        name: c.name ?? "",
        expr: c.expr ?? "",
        renderType: (c.renderType ?? "text") as RenderType,
        width: c.width ?? undefined,
        align: (c.align ?? undefined) as AlignType | undefined,
        hidden: c.hidden ?? undefined,
      })),
      overviewFields: (d.overviewFields ?? []).map((f) => ({
        label: f.label ?? "",
        expr: f.expr ?? "",
        renderType: (f.renderType ?? "text") as RenderType,
      })),
      detailPanels: d.detailPanels ?? [],
      actions: (d.actions ?? []).map((a) => ({
        name: a.name ?? "",
        label: a.label ?? "",
        disabledWhen: a.disabledWhen ?? undefined,
        disabledReason: a.disabledReason ?? undefined,
      })),
    };
  }

  private fallback(gvr: string): DescriptorDef {
    const parts = gvr.split(".");
    const resource = parts.at(-1) ?? gvr;
    const version = parts.at(-2) ?? "";
    const group = parts.slice(0, -2).join(".");
    return {
      group: group === "core" ? "" : group,
      version,
      resource,
      kind: "",
      gvr,
      columns: [
        {name: "Name", expr: "metadata.name", renderType: "text"},
        {name: "Namespace", expr: "metadata.namespace", renderType: "text"},
        {name: "Age", expr: "metadata.creationTimestamp", renderType: "age"},
      ],
      overviewFields: [
        {label: "Namespace", expr: "metadata.namespace", renderType: "text"},
        {label: "Age", expr: "metadata.creationTimestamp", renderType: "age"},
      ],
      detailPanels: ["overview", "yaml"],
      actions: [{name: "delete", label: "Delete"}],
    };
  }

  list(): DescriptorDef[] {
    return Array.from(this.descriptors.values());
  }

  listDiscoveryGVRs(): APIResource[] {
    const out: APIResource[] = [];
    for (const [gvr, r] of this.discovery) {
      if (this.descriptors.has(gvr)) continue;
      if (this.builtins.has(gvr)) continue;
      out.push(r);
    }
    out.sort((a, b) => {
      const kindCmp = a.kind.localeCompare(b.kind);
      if (kindCmp !== 0) return kindCmp;
      return a.gvr.localeCompare(b.gvr);
    });
    return out;
  }

  /** The GVR of a reference that names its kind only, as the list cells of a template hold it. */
  gvrOf({group, apiVersion, kind}: {group?: string; apiVersion?: string; kind?: string}): string | undefined {
    const g = group || (apiVersion?.includes("/") ? apiVersion.split("/")[0] : "") || "core";
    return [...this.discovery.values()].find((r) => r.kind === kind && r.gvr.split(".").slice(0, -2).join(".") === g)?.gvr;
  }

  isClusterScoped(gvr: string): boolean {
    const served = this.discovery.get(gvr);
    return served ? !served.namespaced : (this.get(gvr).clusterScoped ?? false);
  }

  /** Called by Sidebar after each discovery event to update the set of available GVRs. */
  setAvailableGVRs(gvrs: string[]): void {
    this.availableGVRs = new Set(gvrs);
  }

  /**
   * Returns true if the GVR is available on the connected cluster.
   * Before the first discovery event (empty set) returns true to avoid
   * briefly flashing the entire sidebar as disabled on connect.
   */
  isGVRAvailable(gvr: string): boolean {
    if (this.availableGVRs.size === 0) {
      return true;
    }
    return this.availableGVRs.has(gvr);
  }
}

export const descriptorRegistry = new DescriptorRegistry();
