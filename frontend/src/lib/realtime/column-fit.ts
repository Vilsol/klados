// How the columns of a list stand in the room there is, by the rules that the
// native client has, too (internal/ui/list, testdata/list-columns/fit.json).

/** How narrow Name gets before the other columns give way. */
const NARROW_NAME = 200;
/** How many columns have to be in view of a kind without a status. */
const LOOKED = 4;

export interface FitColumn {
  id: string;
  /** Its least width; Name's is what it takes when there is room. */
  width: number;
  pinned?: boolean;
  /** The user chose the width. */
  fixed?: boolean;
}

export interface Fit {
  ids: string[];
  /** The width of Name, if there is one. */
  name?: number;
}

/**
 * First Name gets narrower. Where the columns do not fit then, the namespace
 * goes if it is the only one that the user selected, and the last ones scroll.
 * Where not even the status would be in view, it comes right behind the name,
 * and the namespace behind all others. Neither moves a pinned column, nor any
 * of a user who ordered them: kind is the order that the kind has them in.
 */
export function fitColumns(columns: FitColumn[], kind: string[], room: number, oneNamespace: boolean): Fit {
  const name = columns.find((c) => c.id === "Name");
  if (!name || room <= 0) {
    return {ids: columns.map((c) => c.id), name: name?.width};
  }
  const least = name.fixed ? name.width : Math.min(name.width, NARROW_NAME);
  let shown = columns;
  const others = (of: FitColumn[]) => of.reduce((sum, c) => sum + (c === name ? 0 : c.width), 0);
  const take = (id: string) => {
    const column = shown.find((c) => c.id === id && !c.pinned);
    shown = shown.filter((c) => c !== column);
    return column ? [column] : [];
  };
  const places = columns.filter((c) => !c.pinned).map((c) => kind.indexOf(c.id));
  if (least + others(shown) > room && places.every((at, i) => i === 0 || at >= places[i - 1])) {
    if (oneNamespace) {
      take("Namespace");
    }
    const inView = shown.findIndex((c) => c.id === "Status") + 1 || LOOKED;
    if (least + others(shown.slice(0, inView)) > room) {
      const namespace = take("Namespace");
      const status = take("Status");
      const behind = Math.max(shown.filter((c) => c.pinned).length, shown.indexOf(name) + 1);
      shown = [...shown.slice(0, behind), ...status, ...shown.slice(behind), ...namespace];
    }
  }
  return {ids: shown.map((c) => c.id), name: Math.min(Math.max(room - others(shown), least), name.width)};
}
