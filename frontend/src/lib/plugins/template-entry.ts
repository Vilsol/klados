import type {PluginInfo} from "$api/github.com/Vilsol/klados/internal/plugin/models.js";
import type {Set as UISet} from "$api/github.com/Vilsol/klados/internal/plugin/ui/models.js";
import type {TableColumn} from "./ui/model";

/** The plugin of klados' own templates, a name that no plugin can have (ui.App in internal/plugin/ui/load.go). */
export const APP = "@klados";

/** A slot of docs/PLUGIN_UI.md 4.11 that is drawn from templates. */
export type TemplateSlot =
  | "detailTab"
  | "detailBanner"
  | "overviewField"
  | "listColumn"
  | "contextMenu"
  | "objectAction"
  | "sidebarEntry"
  | "page"
  | "overviewCard"
  | "listBanner"
  | "command"
  | "statusBar"
  | "headerWidget"
  | "settings"
  | "createForm";

/** A template of an active plugin, as ListPlugins tells it (ui.Slot in internal/plugin/ui/slots.go). */
export interface TemplateEntry {
  /** Unique, and the same after a reload of the plugin. */
  key: string;
  plugin: string;
  slot: string;
  id: string;
  /** The kind; "*" for every one, empty for a global slot. */
  gvr: string;
  /** Empty when only an open panel knows it. */
  label: string;
  icon?: string;
  order: number;
  group?: string;
  /** Only an open panel says whether it appears, or under which label. */
  depends: boolean;
  /** Opened with the page, for its content to be there at the first click. */
  ahead?: boolean;
  /** command: more words that find it, and whether the user picks the object of gvr that it is about. */
  keywords?: string[];
  picker?: boolean;
  /** sidebarEntry: where it leads, and whether it has a badge. Its group is the category. */
  to?: {gvr?: string; page?: string};
  badge?: boolean;
  /** listColumn: how it draws, as a view table's column. */
  column?: TableColumn;
}

/** klados' own template for the panel of that name in a descriptor's detailPanels (docs/BUILTIN_PANELS.md). */
export function ownTab(panel: string, gvr: string, label: string): TemplateEntry {
  // What is related reads lists of the namespace: only while somebody looks.
  return {key: panel, plugin: APP, slot: "detailTab", id: panel, gvr, label, order: 0, depends: false, ahead: panel !== "related"};
}

/** What klados itself says above the tabs of an object of a kind: its own banner, else that of every kind. */
export function ownBanner(gvr: string): TemplateEntry {
  const id = gvr === "core.v1.pods" ? "pod-diagnosis" : "warnings";
  return {key: `banner:${id}`, plugin: APP, slot: "detailBanner", id, gvr, label: "", order: 0, depends: true};
}

/** klados' own page of that id. */
export function ownPage(id: string, label: string): TemplateEntry {
  return {key: id, plugin: APP, slot: "page", id, gvr: "", label, order: 0, depends: false};
}

/** The templates of the plugins that run, in the order they stand in: by order, then plugin and id. */
export function templateEntries(plugins: (Pick<PluginInfo, "name" | "status"> & {ui?: Pick<UISet, "slots">})[]): TemplateEntry[] {
  return plugins
    .filter((p) => p.status === "active")
    .flatMap((p) =>
      (p.ui?.slots ?? []).map(
        ({gvr = "", label = "", order = 100, depends = false, column, ...rest}): TemplateEntry => ({
          ...rest,
          key: `template:${p.name}/${rest.slot}/${rest.id}`,
          plugin: p.name,
          gvr,
          label,
          order,
          depends,
          column: column as TableColumn | undefined,
        }),
      ),
    )
    .sort((a, b) => a.order - b.order || (a.key < b.key ? -1 : 1));
}

/**
 * Puts templates among the app's own entries, which have the orders 100, 200
 * and so on (docs/PLUGIN_UI.md 3.2). At the same order the app's comes first.
 */
export function placed<T>(own: readonly T[], templates: readonly {order: number; entry: T}[]): T[] {
  const all = [...own.map((entry, i) => ({order: 100 * (i + 1), entry})), ...templates];
  return all.sort((a, b) => a.order - b.order).map((e) => e.entry);
}
