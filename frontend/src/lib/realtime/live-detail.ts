// What ResourceDetail and its panels read about the watched object besides the
// object itself: overview fields and action enablement as the server
// evaluated them, and where the object lives.

import {getContext, setContext} from "svelte";
import type {ActionDef, DescriptorDef, OverviewFieldDef} from "$lib/registry/index";
import {cellValue} from "./cells";
import type {ObjectStore} from "./object-store.svelte";

export interface LiveDetail {
  /** The server's value of the overview field. */
  overview(field: Pick<OverviewFieldDef, "label">): unknown;
  /** The server's verdict on the action's disabledWhen. */
  actionDisabled(name: string): boolean;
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

export function createLiveDetail(store: ObjectStore, where: () => {context: string; gvr: string}): LiveDetail {
  return {
    overview(field) {
      return cellValue(store.cell(overviewCellId(field)));
    },
    actionDisabled(name) {
      return cellValue(store.cell(actionCellId({name}))) === true;
    },
    where,
  };
}

export function setLiveDetail(detail: LiveDetail): void {
  setContext(KEY, detail);
}

/** The watched object's LiveDetail; ResourceDetail renders only inside LiveResourceDetail, which sets it. */
export function liveDetail(): LiveDetail {
  const detail = getContext<LiveDetail | undefined>(KEY);
  if (!detail) {
    throw new Error("liveDetail() outside LiveResourceDetail");
  }
  return detail;
}
