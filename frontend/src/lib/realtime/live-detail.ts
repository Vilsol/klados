// What ResourceDetail and its panels read when the object comes from a live
// watch instead of a fetched copy: overview fields and action enablement as
// the server evaluated them, and the panels that have a realtime counterpart.
// Absent (the classic path), every consumer behaves as before.

import {type Component, getContext, setContext} from "svelte";
import type {ActionDef, DescriptorDef, OverviewFieldDef} from "$lib/registry/index";
import type {KubernetesResource} from "$lib/types";
import {cellValue} from "./cells";
import type {ObjectStore} from "./object-store.svelte";

export type LivePanel = Component<KubernetesResource>;

export interface LiveDetail {
  /** The server's value of the overview field whose expression is expr. */
  overview(expr: string): unknown;
  /** The server's verdict on the action's disabledWhen. */
  actionDisabled(name: string): boolean;
  /** Panels replacing the classic ones by panel id. */
  readonly panels: ReadonlyMap<string, LivePanel>;
  /** Replaces PodDiagnosisBanner. */
  readonly banner: LivePanel;
  /** Where the object lives, for panels that read it directly (a Secret's values). */
  where(): {context: string; gvr: string};
}

const KEY = Symbol("klados:live-detail");

export function overviewCellId(field: Pick<OverviewFieldDef, "label">): string {
  return `overview:${field.label}`;
}

export function actionCellId(action: Pick<ActionDef, "name">): string {
  return `action:${action.name}`;
}

/** The cell ids an object watch needs so ResourceDetail can render from the server's cells. */
export function detailCellIds(descriptor: DescriptorDef | null | undefined): string[] {
  if (!descriptor) {
    return [];
  }
  const ids = descriptor.overviewFields.map(overviewCellId);
  for (const a of descriptor.actions) {
    if (a.disabledWhen) {
      ids.push(actionCellId(a));
    }
  }
  return ids;
}

export function createLiveDetail(
  store: ObjectStore,
  descriptor: () => DescriptorDef,
  panels: ReadonlyMap<string, LivePanel>,
  banner: LivePanel,
  where: () => {context: string; gvr: string},
): LiveDetail {
  return {
    overview(expr) {
      const field = descriptor().overviewFields.find((f) => f.expr === expr);
      return field ? cellValue(store.cell(overviewCellId(field))) : undefined;
    },
    actionDisabled(name) {
      return cellValue(store.cell(actionCellId({name}))) === true;
    },
    panels,
    banner,
    where,
  };
}

export function setLiveDetail(detail: LiveDetail): void {
  setContext(KEY, detail);
}

export function liveDetail(): LiveDetail | undefined {
  return getContext<LiveDetail | undefined>(KEY);
}
