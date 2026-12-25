// Column state for a view list, keyed by stable column id (section 6.2):
// show, hide, reorder, resize, pin, sort. Persisted through the per-GVR
// column prefs; ids default to the column name.

import {
  DeleteColumnPrefs,
  GetColumnPrefs,
  GetCompactRows,
  SetColumnPrefs,
  SetCompactRows,
} from "$api/github.com/Vilsol/klados/internal/services/configservice.js";
import {ColumnSettings, GVRColumnPrefs, SortPrefs} from "$api/github.com/Vilsol/klados/internal/config/models.js";
import {type AlignType, type ColumnDef, defaultAlign, descriptorRegistry, type RenderType} from "../registry/index";
import {type RegisteredListColumn, slotRegistry} from "../plugins/slots.svelte.js";
import {preferencesStore} from "../stores/preferences.svelte";
import {COLUMN_ALIGN, viewColumnWidth} from "../plugins/ui/collections/column-width";
import type {TemplateEntry} from "../plugins/template-entry";
import type {TableColumn} from "../plugins/ui/model";
import type {ListSort} from "./view-store.svelte";

export interface ViewColumn {
  id: string;
  name: string;
  renderType: RenderType;
  align: AlignType;
  width?: number;
  /** Its share of the space left over, 1 without. */
  grow?: number;
  hidden?: boolean;
  plugin?: RegisteredListColumn;
  /** A plugin's listColumn template: its cells have ids of their own. */
  template?: TableColumn;
  entry?: TemplateEntry;
  /** false: the header does not sort. */
  sortable?: boolean;
  /** The header stands where the cells do. */
  alignHeader?: boolean;
}

/** The descriptor column's id. Descriptors do not carry one yet; it defaults to the name. */
export function columnId(c: Pick<ColumnDef, "name">): string {
  return c.name;
}

/** The view column ids that draw a column. */
export function cellIds(c: ViewColumn): string[] {
  if (c.template) {
    return Object.values((c.template.cell?.parts ?? {}) as Record<string, string>);
  }
  return [c.id, ...Object.keys(c.plugin?.inputs ?? {}).map((name) => `${c.id}:${name}`)];
}

/** The column that can be neither hidden nor unpinned by the column picker. */
export const NAME_COLUMN = "Name";

export class ViewColumns {
  /** Visible columns in display order, pinned first. */
  visible = $state<ViewColumn[]>([]);
  all = $state<{col: ViewColumn; visible: boolean}[]>([]);
  sort = $state<ListSort | null>(null);
  compact = $state(false);
  ready = $state(false);
  #pinned = $state<Set<string>>(new Set());
  #gvr = "";
  #saveTimer: ReturnType<typeof setTimeout> | null = null;

  async load(gvr: string): Promise<void> {
    if (this.#saveTimer !== null) {
      this.#save();
    }
    this.#gvr = gvr;
    const [prefs, compact] = await Promise.all([GetColumnPrefs(gvr), GetCompactRows()]);
    if (this.#gvr !== gvr) {
      return;
    }
    this.compact = compact;
    this.#apply(prefs);
    this.ready = true;
  }

  pinnedIds(): string[] {
    return this.visible.filter((c) => this.#pinned.has(c.id)).map((c) => c.id);
  }

  isPinned(id: string): boolean {
    return this.#pinned.has(id);
  }

  byId(id: string): ViewColumn | undefined {
    return this.all.find((e) => e.col.id === id)?.col;
  }

  /** The sort as the engine knows it: a template's column is sorted by a cell of its own. */
  get viewSort(): ListSort | null {
    const template = this.sort && this.byId(this.sort.columnId)?.template;
    if (!this.sort || !template) {
      return this.sort;
    }
    return template.sort ? {columnId: template.sort, descending: this.sort.descending} : null;
  }

  setVisible(id: string, visible: boolean): void {
    if (id === NAME_COLUMN || (!visible && this.#pinned.has(id))) {
      return;
    }
    const entry = this.all.find((e) => e.col.id === id);
    if (!entry || entry.visible === visible) {
      return;
    }
    this.all = this.all.map((e) => (e.col.id === id ? {...e, visible} : e));
    this.visible = visible ? [...this.visible, entry.col] : this.visible.filter((c) => c.id !== id);
    this.#save();
  }

  reorder(ids: string[]): void {
    const current = new Set(this.visible.map((c) => c.id));
    const named = ids.filter((id) => current.has(id) && !this.#pinned.has(id));
    const namedSet = new Set(named);
    const pinned = this.visible.filter((c) => this.#pinned.has(c.id)).map((c) => c.id);
    const trailing = this.visible.map((c) => c.id).filter((id) => !(namedSet.has(id) || this.#pinned.has(id)));
    const byId = new Map(this.visible.map((c) => [c.id, c]));
    this.visible = [...pinned, ...named, ...trailing].map((id) => byId.get(id)).filter((c): c is ViewColumn => c !== undefined);
    this.#save();
  }

  resize(id: string, width: number): void {
    this.visible = this.visible.map((c) => (c.id === id ? {...c, width} : c));
    this.all = this.all.map((e) => (e.col.id === id ? {...e, col: {...e.col, width}} : e));
    this.#debouncedSave();
  }

  setSort(id: string, descending: boolean): void {
    this.sort = {columnId: id, descending};
    this.#save();
  }

  setPinned(id: string, pinned: boolean): void {
    const col = this.visible.find((c) => c.id === id);
    if (!col) {
      return;
    }
    const next = new Set(this.#pinned);
    if (pinned) {
      next.add(id);
    } else {
      next.delete(id);
    }
    this.#pinned = next;
    const without = this.visible.filter((c) => c.id !== id);
    const pinnedCount = without.filter((c) => next.has(c.id)).length;
    this.visible = [...without.slice(0, pinnedCount), col, ...without.slice(pinnedCount)];
    this.#save();
  }

  reset(): void {
    this.#cancelSave();
    DeleteColumnPrefs(this.#gvr);
    this.#apply(null);
  }

  async setCompact(value: boolean): Promise<void> {
    this.compact = value;
    await SetCompactRows(value);
  }

  #apply(prefs: GVRColumnPrefs | null): void {
    const pool: ViewColumn[] = descriptorRegistry.get(this.#gvr).columns.map((c) => ({
      id: columnId(c),
      name: c.name,
      renderType: c.renderType,
      align: c.align ?? defaultAlign(c.renderType),
      width: c.width,
      hidden: c.hidden,
    }));
    for (const p of slotRegistry.getListColumns(this.#gvr)) {
      pool.push({id: p.columnId, name: p.label, renderType: "plugin", align: "left", width: p.width, plugin: p});
    }
    for (const entry of slotRegistry.getTemplates("listColumn", this.#gvr)) {
      const {plugin, id, column} = entry;
      if (column) {
        pool.push({
          id: `${plugin}/${id}`,
          name: column.label,
          renderType: "template",
          align: COLUMN_ALIGN[column.align ?? "start"],
          alignHeader: true,
          width: viewColumnWidth(column),
          hidden: column.hidden,
          sortable: column.sort !== undefined,
          template: column,
          entry,
        });
      }
    }
    for (const c of preferencesStore.prefs.userColumns?.[this.#gvr] ?? []) {
      const id = c.id || c.name;
      const renderType = c.renderType || "text";
      if (id && !pool.some((p) => p.id === id)) {
        pool.push({id, name: c.name, renderType, align: c.align || defaultAlign(renderType), width: c.width, hidden: c.hidden});
      }
    }
    const byId = new Map(pool.map((c) => [c.id, c]));
    for (const [id, settings] of Object.entries(prefs?.columns ?? {})) {
      const col = byId.get(id);
      if (col && settings?.width !== undefined) {
        byId.set(id, {...col, width: settings.width});
      }
    }

    let visibleIds: string[];
    if (prefs?.order && prefs.order.length > 0) {
      visibleIds = prefs.order.filter((id) => byId.has(id));
      const known = new Set(prefs.knownColumns ?? []);
      for (const [i, c] of pool.entries()) {
        if (known.has(c.id) || c.hidden || visibleIds.includes(c.id)) {
          continue;
        }
        const prev = pool
          .slice(0, i)
          .reverse()
          .find((p) => visibleIds.includes(p.id));
        visibleIds.splice(prev ? visibleIds.indexOf(prev.id) + 1 : 0, 0, c.id);
      }
    } else {
      visibleIds = pool.filter((c) => !c.hidden).map((c) => c.id);
    }
    const visibleSet = new Set(visibleIds);
    const explicit = prefs?.pinned ?? [];
    const pinned =
      explicit.length > 0 ? explicit.filter((id) => visibleSet.has(id)) : prefs === null && visibleSet.has(NAME_COLUMN) ? [NAME_COLUMN] : [];
    this.#pinned = new Set(pinned);
    this.visible = [...pinned, ...visibleIds.filter((id) => !this.#pinned.has(id))]
      .map((id) => byId.get(id))
      .filter((c): c is ViewColumn => c !== undefined);
    this.all = pool.map((c) => ({col: byId.get(c.id) ?? c, visible: visibleSet.has(c.id)}));

    if (prefs?.sort) {
      this.sort = {columnId: prefs.sort.column, descending: prefs.sort.direction === "desc"};
    } else {
      const age = this.visible.find((c) => c.renderType === "age");
      this.sort = age ? {columnId: age.id, descending: true} : null;
    }
  }

  #prefs(): GVRColumnPrefs {
    return new GVRColumnPrefs({
      order: this.visible.map((c) => c.id),
      columns: Object.fromEntries(
        this.all.filter(({col}) => col.width !== undefined).map(({col}) => [col.id, new ColumnSettings({width: col.width})]),
      ),
      sort: this.sort ? new SortPrefs({column: this.sort.columnId, direction: this.sort.descending ? "desc" : "asc"}) : null,
      pinned: [...this.#pinned],
      knownColumns: this.all.map(({col}) => col.id),
    });
  }

  #cancelSave(): void {
    if (this.#saveTimer !== null) {
      clearTimeout(this.#saveTimer);
      this.#saveTimer = null;
    }
  }

  #save(): void {
    this.#cancelSave();
    SetColumnPrefs(this.#gvr, this.#prefs());
  }

  #debouncedSave(): void {
    this.#cancelSave();
    this.#saveTimer = setTimeout(() => {
      this.#saveTimer = null;
      SetColumnPrefs(this.#gvr, this.#prefs());
    }, 300);
  }
}
