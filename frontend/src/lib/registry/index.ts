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

/** A plugin's descriptor, which may leave out tabs and actions of klados. */
type PluginDescriptor = DescriptorDef & {without: string[]};

function defOf(d: Omit<Descriptor, "available">): DescriptorDef {
  return {
    group: d.group ?? "",
    version: d.version ?? "",
    resource: d.resource ?? "",
    kind: d.kind ?? "",
    gvr: `${d.group === "" ? "core" : d.group}.${d.version}.${d.resource}`,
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
  };
}

const distinct = (names: string[]) => [...new Set(names)];

/** The actions with those of more that they lack. */
const withActions = (own: ActionDef[], more: ActionDef[]) => {
  const all = [...own, ...more];
  return all.filter((a, i) => all.findIndex((o) => o.name === a.name) === i);
};

class DescriptorRegistry {
  private descriptors = new Map<string, DescriptorDef>();
  /** What plugins have for kinds without a built-in descriptor. */
  private ofPlugins = new Map<string, PluginDescriptor[]>();
  private readonly builtins = new Map<string, DescriptorDef>();
  private availableGVRs = new Set<string>();
  private discovery = new Map<string, APIResource>();
  private readonly pluginAnswers = new Order();
  private pluginDefs: (Descriptor | null)[] = [];

  async load() {
    try {
      const defs: (Descriptor | null)[] | null = await GetDescriptors();
      this.builtins.clear();
      for (const d of defs ?? []) {
        if (!d) {
          continue;
        }
        const def = defOf(d);
        this.builtins.set(def.gvr, def);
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
  // followPlugins calls this, which may be before load() has the builtins: it then
  // says itself when they are there.
  async reloadPlugins() {
    await this.mergePluginDescriptors();
    if (this.builtins.size > 0) {
      setRegistryLoaded();
    }
  }

  private async mergePluginDescriptors() {
    const newest = this.pluginAnswers.ask();
    const read: (Descriptor | null)[] | null = await GetPluginDescriptors().catch((e: unknown) => {
      log.error("Failed to load plugin descriptors", {error: String(e)});
      return this.pluginDefs;
    });
    if (!newest()) {
      return;
    }
    this.pluginDefs = read ?? [];
    const descriptors = new Map(this.builtins);
    const ofPlugins = new Map<string, PluginDescriptor[]>();
    try {
      for (const d of this.pluginDefs) {
        if (!d) {
          continue;
        }
        const of: PluginDescriptor = {...defOf(d), without: d.without ?? []};
        of.columnsOf = of.columns.length || d.kladosColumns ? {plugin: d.plugin ?? "", kladosInstead: d.kladosColumns ?? false} : undefined;
        of.overviewFields = of.overviewFields.map((f) => ({...f, plugin: d.plugin}));
        const existing = this.builtins.has(of.gvr) ? descriptors.get(of.gvr) : undefined;
        if (existing) {
          // Create a new object — never mutate builtins references.
          // Plugin columns replace built-in columns; panels/actions are additive.
          descriptors.set(of.gvr, {
            ...existing,
            columnsOf: of.columnsOf ?? existing.columnsOf,
            columns: of.columns.length > 0 ? of.columns : existing.columns,
            overviewFields: [...existing.overviewFields, ...of.overviewFields],
            detailPanels: distinct([...existing.detailPanels, ...of.detailPanels]),
            actions: withActions(existing.actions, of.actions),
          });
        } else {
          ofPlugins.set(of.gvr, [...(ofPlugins.get(of.gvr) ?? []), of]);
        }
      }
    } catch (e) {
      log.error("Failed to load plugin descriptors", {error: String(e)});
    }
    this.descriptors = descriptors;
    this.ofPlugins = ofPlugins;
  }

  /**
   * A kind that klados knows from the cluster alone, with what plugins have for it: resource.WithPlugins, which
   * testdata/plugin_descriptors.json keeps like this. Columns take the place of klados' own and the rest is added,
   * but for what a plugin leaves out.
   */
  private extended(gvr: string, plugins: PluginDescriptor[]): DescriptorDef {
    const known = this.fromDiscovery(gvr);
    const own = known ?? this.fallback(gvr);
    const without = new Set(plugins.flatMap((d) => d.without));
    const fields = plugins.flatMap((d) => d.overviewFields);
    const clusterScoped = known ? (known.clusterScoped ?? false) : plugins.some((d) => d.clusterScoped);
    const columns = plugins.findLast((d) => d.columns.length > 0)?.columns ?? own.columns;
    return {
      ...own,
      kind: own.kind || (plugins.find((d) => d.kind)?.kind ?? ""),
      clusterScoped,
      columnsOf: plugins.findLast((d) => d.columnsOf)?.columnsOf,
      columns: clusterScoped ? columns.filter((c) => c.name !== "Namespace") : columns,
      overviewFields: [...own.overviewFields.filter((f) => !fields.some((o) => o.label === f.label)), ...fields],
      detailPanels: distinct([...plugins.flatMap((d) => d.detailPanels), ...own.detailPanels.filter((p) => p === "yaml" || !without.has(p))]),
      actions: withActions(
        own.actions.filter((a) => a.name === "delete" || !without.has(a.name)),
        plugins.flatMap((d) => d.actions),
      ),
    };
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
    const plugins = this.ofPlugins.get(gvr);
    const d = this.descriptors.get(gvr) ?? (plugins ? this.extended(gvr, plugins) : (this.fromDiscovery(gvr) ?? this.fallback(gvr)));
    return this.withControlledBy(d);
  }

  private fromDiscovery(gvr: string): DescriptorDef | undefined {
    const r = this.discovery.get(gvr);
    if (!r) return undefined;
    return {...defOf(generateDescriptor(r)), gvr};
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
    return [...this.descriptors.values(), ...[...this.ofPlugins].map(([gvr, plugins]) => this.extended(gvr, plugins))];
  }

  listDiscoveryGVRs(): APIResource[] {
    const out: APIResource[] = [];
    for (const [gvr, r] of this.discovery) {
      if (this.descriptors.has(gvr) || this.ofPlugins.has(gvr)) continue;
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
