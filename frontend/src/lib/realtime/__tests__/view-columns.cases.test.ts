// The rules of list columns that both clients have: testdata/list-columns,
// which internal/ui/list runs too.

import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import type {GVRColumnPrefs} from "$api/github.com/Vilsol/klados/internal/config/models.js";
import table from "../../../../../testdata/list-columns/cases.json" with {type: "json"};
import fits from "../../../../../testdata/list-columns/fit.json" with {type: "json"};

const saves: (GVRColumnPrefs | "reset")[] = [];
let stored: GVRColumnPrefs | null = null;

vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetColumnPrefs: () => Promise.resolve(stored),
  GetCompactRows: () => Promise.resolve(false),
  SetColumnPrefs: (_gvr: string, prefs: GVRColumnPrefs) => saves.push(JSON.parse(JSON.stringify(prefs))),
  DeleteColumnPrefs: () => saves.push("reset"),
  SetCompactRows: () => Promise.resolve(),
}));

import {slotRegistry} from "../../plugins/slots.svelte.js";
import {type ColumnDef, descriptorRegistry} from "../../registry/index";
import {preferencesStore} from "../../stores/preferences.svelte";
import {fitColumns} from "../column-fit";
import {ViewColumns} from "../view-columns.svelte";

interface Case {
  name: string;
  columns?: {id: string; type: string; hidden?: boolean}[];
  plugins?: {id: string; label: string; width?: number}[];
  prefs?: GVRColumnPrefs | null;
  do?: [string, string, (string | number)?][];
  want: {
    shown: string[];
    pinned: string[];
    hidden: string[];
    widths?: Record<string, number>;
    sort: [string, string] | null;
    saved: boolean | "reset";
  };
}

const {pods, cases} = table as unknown as {
  pods: NonNullable<Case["columns"]>;
  cases: Case[];
};

function step(c: ViewColumns, [what, id, arg]: [string, string, (string | number)?]): void {
  switch (what) {
    case "show":
    case "hide":
      c.setVisible(id, what === "show");
      break;
    case "pin":
    case "unpin":
      c.setPinned(id, what === "pin");
      break;
    case "move": {
      // As ViewTable hands over the order after a drag.
      const ids = c.visible.map((v) => v.id).filter((v) => v !== id && !c.isPinned(v));
      ids.splice(arg as number, 0, id);
      c.reorder(ids);
      break;
    }
    case "width":
      c.resize(id, arg as number);
      vi.runAllTimers();
      break;
    case "sort":
      c.setSort(id, arg === "desc");
      break;
    case "reset":
      c.reset();
      break;
    default:
      throw new Error(`no step is called ${what}`);
  }
}

function state(c: ViewColumns, widths: Record<string, number> = {}) {
  return {
    shown: c.visible.map((v) => v.id),
    pinned: c.pinnedIds(),
    hidden: c.all.filter((e) => !e.visible).map((e) => e.col.id),
    widths: Object.fromEntries(Object.keys(widths).map((id) => [id, c.byId(id)?.width])),
    sort: c.sort ? [c.sort.columnId, c.sort.descending ? "desc" : "asc"] : null,
  };
}

describe("list columns, the cases both clients have", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    saves.length = 0;
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it.each(cases)("$name", async (c) => {
    const defs = (c.columns ?? pods).map((d) => ({name: d.id, renderType: d.type, hidden: d.hidden}) as ColumnDef);
    vi.spyOn(descriptorRegistry, "get").mockReturnValue({columns: defs} as ReturnType<typeof descriptorRegistry.get>);
    vi.spyOn(slotRegistry, "getListColumns").mockReturnValue(
      (c.plugins ?? []).map((p) => ({columnId: p.id, label: p.label, width: p.width})) as ReturnType<typeof slotRegistry.getListColumns>,
    );
    const {saved, ...want} = {widths: {}, ...c.want};

    stored = c.prefs ?? null;
    const columns = new ViewColumns();
    await columns.load("core.v1.pods");
    for (const s of c.do ?? []) {
      step(columns, s);
    }
    expect(state(columns, want.widths)).toEqual(want);

    const last = saves.at(-1);
    if (typeof saved !== "boolean" || !saved) {
      expect(last ?? false).toBe(saved);
      return;
    }
    stored = last as GVRColumnPrefs;
    const again = new ViewColumns();
    await again.load("core.v1.pods");
    expect(state(again, want.widths)).toEqual(want);
  });
});

it("has the columns that the user added in config.json after the others, each once", async () => {
  stored = null;
  preferencesStore.prefs.userColumns = {
    "core.v1.pods": [
      {name: "Name", expr: "metadata.uid"},
      {name: "Team", expr: "metadata.labels.team", renderType: "badge", width: 90},
      {id: "mine", name: "Hidden", expr: "metadata.uid", hidden: true},
    ],
  };
  try {
    const columns = new ViewColumns();
    await columns.load("core.v1.pods");
    expect(columns.visible.filter((c) => c.id === "Name").length).toBe(1);
    expect(columns.visible.at(-1)).toMatchObject({id: "Team", name: "Team", renderType: "badge", width: 90});
    expect(columns.all.at(-1)).toMatchObject({visible: false, col: {id: "mine", name: "Hidden", renderType: "text"}});
  } finally {
    preferencesStore.prefs.userColumns = undefined;
  }
});

it("saves a width that was just set when another kind is opened", async () => {
  stored = null;
  saves.length = 0;
  const columns = new ViewColumns();
  await columns.load("core.v1.pods");
  const id = columns.visible[0].id;
  columns.resize(id, 321);
  await columns.load("core.v1.nodes");
  expect(saves).toMatchObject([{columns: {[id]: {width: 321}}}]);
});

interface FitCase {
  name: string;
  kind?: [string, number][];
  shown?: string[];
  pinned?: string[];
  fixed?: string[];
  room: number;
  one?: boolean;
  want: string[];
  width: number;
}

describe("the columns in the room there is, the cases both clients have", () => {
  it.each(fits.cases as unknown as FitCase[])("$name", (c) => {
    const kind = c.kind ?? (fits.pods as [string, number][]);
    const pinned = c.pinned ?? ["Name"];
    const ids = c.shown ?? kind.map(([id]) => id);
    const columns = [...ids.filter((id) => pinned.includes(id)), ...ids.filter((id) => !pinned.includes(id))].map((id) => ({
      id,
      width: kind.find(([k]) => k === id)?.[1] ?? 0,
      pinned: pinned.includes(id),
      fixed: c.fixed?.includes(id),
    }));
    const order = kind.map(([id]) => id);
    expect(fitColumns(columns, order, c.room, c.one === true)).toEqual({ids: c.want, name: c.width});
  });
});
