import {create} from "@bufbuild/protobuf";
import {describe, expect, it} from "vitest";
import {FacetRequest_Kind, FacetResultSchema, FilterTerm_Field} from "../../../gen/klados/v1/realtime_pb";
import {parseSearch, quoted} from "../../search/parser";
import {queryToSavedFilter, savedFilterToQuery} from "../../search/serialize";
import {filterColumns, filterTerms, suggestionRequest} from "../search";

const columns = filterColumns([
  {id: "Status", name: "Status", renderType: "badge"},
  {id: "Nominated Node", name: "Nominated Node", renderType: "text"},
  {id: "Age", name: "Age", renderType: "age"},
  {id: "node-annotator/taints", name: "Taints", renderType: "plugin"},
  {
    id: "acme/state",
    name: "State",
    renderType: "template",
    template: {id: "s", label: "State", cell: {t: "badge", main: "badge", parts: {badge: "cel:state(self)", tone: "cel:tone(self)"}, options: {empty: "-", variant: "pill"}}},
  },
  {
    id: "acme/since",
    name: "Since",
    renderType: "template",
    template: {id: "t", label: "Since", cell: {t: "time", main: "time", parts: {time: "cel:since"}, options: {empty: "-"}}},
  },
]);
const CELL = FilterTerm_Field.CELL;
const sent = (query: string) => filterTerms(parseSearch(query), columns);

describe("a filter by a column's values", () => {
  it("names the columns with short values, by the cell that is shown", () => {
    expect(columns.map((c) => [c.key, c.cell])).toEqual([
      ["status", "Status"],
      ["nominated-node", "Nominated Node"],
      ["node-annotator/taints", "node-annotator/taints"],
      ["acme/state", "cel:state(self)"],
    ]);
  });

  it.each([
    ["column:status=Running", [{field: CELL, key: "Status", values: ["Running"], negated: false}]],
    ["col:STATUS=Running", [{field: CELL, key: "Status", values: ["Running"], negated: false}]],
    [
      "column:status=Running web col:status=Pending -col:status=Failed",
      [
        {field: CELL, key: "Status", values: ["Running", "Pending"], negated: false},
        {field: FilterTerm_Field.NAME, value: "web", negated: false},
        {field: CELL, key: "Status", values: ["Failed"], negated: true},
      ],
    ],
    ['column:"status=Not Ready"', [{field: CELL, key: "Status", values: ["Not Ready"], negated: false}]],
    ["column:nominated-node=a=b", [{field: CELL, key: "Nominated Node", values: ["a=b"], negated: false}]],
    ["column:status", [{field: CELL, key: "Status", values: [""], negated: true}]],
    ["-column:status", [{field: CELL, key: "Status", values: [""], negated: false}]],
    // On its way: the rows stay as they are.
    ["column:", []],
    ["col:", []],
    ["column:sta", []],
    ["column:status=", []],
    // The server says that there is none.
    ["column:gone/x=1", [{field: CELL, key: "gone/x", values: ["1"], negated: false}]],
  ])("%s", (query, want) => {
    expect(sent(query)).toEqual(want);
  });

  it("keeps a value with spaces or quotes in one piece, in a saved filter too", () => {
    for (const value of ["Ready, SchedulingDisabled", 'say "hi"', "it's", "plain", "(a)"]) {
      const query = `column:${quoted(`status=${value}`)}`;
      expect(sent(query)).toEqual([{field: CELL, key: "Status", values: [value], negated: false}]);
      const saved = savedFilterToQuery({name: "x", ...queryToSavedFilter(`${query} web`)});
      expect(sent(saved)).toEqual(sent(`${query} web`));
    }
  });
});

describe("what is offered for a column", () => {
  const words = (query: string) => {
    const req = suggestionRequest(query, columns);
    return "static" in req ? req.static.map((s) => s.word ?? s.value) : undefined;
  };

  it("the qualifier, then the columns by name", () => {
    expect(words("col")).toEqual(["column:"]);
    expect(words("web ")).toContain("column:");
    expect(words("column:")).toEqual(["column:status=", "column:nominated-node=", "column:node-annotator/taints=", "column:acme/state="]);
    expect(words("-col:tain")).toEqual(["-column:node-annotator/taints="]);
    expect(words("column:nope=")).toEqual(["This list has no column nope"]);
  });

  it("the values with their counts, and what is in none", () => {
    const req = suggestionRequest("web col:acme/state=Re", columns);
    if (!("facet" in req && req.as)) {
      throw new Error("no facet");
    }
    expect(req.facet).toEqual({kind: FacetRequest_Kind.CELL, key: "cel:state(self)", prefix: "Re"});
    const result = create(FacetResultSchema, {
      values: [
        {value: "Not Ready", count: 7},
        {value: "", count: 2},
      ],
      truncated: true,
      rows: 13,
      rest: {pending: 3, error: 1},
    });
    expect(req.as(result)).toEqual([
      expect.objectContaining({value: "Not Ready", count: 7, word: 'column:"acme/state=Not Ready" '}),
      expect.objectContaining({value: "(no value)", count: 2, word: "-column:acme/state "}),
      {value: "More values: type the start of one", note: true},
      {value: "3 rows not loaded yet", note: true},
      {value: "1 row without a known value", note: true},
    ]);
    const without = suggestionRequest("-col:acme/state=", columns);
    if (!("facet" in without && without.as)) {
      throw new Error("no facet");
    }
    expect(without.as(result)[1].word).toBe("column:acme/state ");
    expect(without.as(create(FacetResultSchema, {truncated: true, rows: 20000, rest: {other: 20000}}))).toEqual([
      {value: "Too many different values to list", note: true},
    ]);
  });
});
