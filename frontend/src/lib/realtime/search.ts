// SmartSearch terms as a server-side Filter, and its suggestions as Facets
// requests (section 6.7). Semantics match frontend/src/lib/search/filter.ts.

import type {MessageInitShape} from "@bufbuild/protobuf";
import {FacetRequest_Kind, type FacetResult, FilterTerm_Field, type FilterTermSchema} from "../../gen/klados/v1/realtime_pb";
import {getSuggestions, type Suggestion} from "../search/autocomplete";
import {quoted, type SearchTerm} from "../search/parser";
import type {FacetRequestInit} from "./client";
import type {ViewColumn} from "./view-columns.svelte";

export type FilterTermInit = MessageInitShape<typeof FilterTermSchema>;

const COLUMN_WORD = /^col(umn)?:$/i;

const FIELDS: Record<string, FilterTerm_Field> = {
  text: FilterTerm_Field.NAME,
  phrase: FilterTerm_Field.NAME,
  name: FilterTerm_Field.NAME,
  namespace: FilterTerm_Field.NAMESPACE,
  label: FilterTerm_Field.LABEL,
  annotation: FilterTerm_Field.ANNOTATION,
};

/** A column to filter by its values: column:<key>=<value>. */
export interface FilterColumn {
  key: string;
  name: string;
  cell: string;
}

const COUNTED = new Set(["text", "badge", "number", "quantity", "bool"]);

/** The columns whose cells are short values, under names without spaces. */
export function filterColumns(columns: Pick<ViewColumn, "id" | "name" | "renderType" | "template">[]): FilterColumn[] {
  const out: FilterColumn[] = [];
  for (const c of columns) {
    const {t = "", main = "", parts = {}} = (c.template?.cell ?? {}) as {t?: string; main?: string; parts?: Record<string, string>};
    const cell = c.template ? (COUNTED.has(t) ? parts[main] : undefined) : ["age", "containers", "controlledBy"].includes(c.renderType) ? undefined : c.id;
    if (cell) {
      out.push({key: c.id.toLowerCase().replace(/\s+/g, "-"), name: c.name, cell});
    }
  }
  return out;
}

const cellOf = (key: string, columns: FilterColumn[]) => columns.find((c) => c.key === key.toLowerCase())?.cell;

/**
 * Terms the client filter would ignore (unknown types match everything) are left out, and so is column: until it
 * says a column. Values of one column are alternatives; column:<key> alone is any value.
 */
export function filterTerms(terms: SearchTerm[], columns: FilterColumn[] = []): FilterTermInit[] {
  const out: FilterTermInit[] = [];
  const byColumn = new Map<string, string[]>();
  for (const t of terms) {
    if (t.type === "column") {
      const eq = t.value.indexOf("=");
      const name = eq === -1 ? t.value : t.value.slice(0, eq);
      const value = eq === -1 ? "" : t.value.slice(eq + 1);
      const cell = cellOf(name, columns);
      if (!(cell || value) || (eq !== -1 && !value)) {
        continue;
      }
      // One the list has not (its plugin is gone) goes out as it is: the server says so.
      const key = cell ?? name;
      const negated = eq === -1 ? !t.negated : t.negated;
      const values = byColumn.get(`${negated}${key}`);
      if (values) {
        values.push(value);
      } else {
        const first = [value];
        byColumn.set(`${negated}${key}`, first);
        out.push({field: FilterTerm_Field.CELL, key, values: first, negated});
      }
      continue;
    }
    if (t.type === "text" && COLUMN_WORD.test(t.value)) {
      continue;
    }
    const field = FIELDS[t.type];
    if (field !== undefined) {
      out.push({field, value: t.value, negated: t.negated});
    }
  }
  return out;
}

const ALIASES: Record<string, string> = {"col:": "column:", "l:": "label:", "ann:": "annotation:", "n:": "name:", "ns:": "namespace:"};

/**
 * What the token under the cursor needs: static qualifier suggestions, or one
 * facet request whose answer becomes the suggestions (as, when it says more
 * than the values).
 */
export function suggestionRequest(
  input: string,
  columns: FilterColumn[] = [],
): {static: Suggestion[]} | {facet: FacetRequestInit; as?: (result: FacetResult | undefined) => Suggestion[]} {
  const token = input.slice(input.lastIndexOf(" ") + 1);
  const stripped = token.startsWith("-") ? token.slice(1) : token;
  const colon = stripped.indexOf(":");
  if (colon === -1) {
    const words = getSuggestions(input, input.length, []);
    return {static: columns.length > 0 && "column:".startsWith(stripped.toLowerCase()) ? [...words, COLUMN_QUALIFIER] : words};
  }
  const qualifier = ALIASES[stripped.slice(0, colon + 1)] ?? stripped.slice(0, colon + 1);
  const rest = stripped.slice(colon + 1);
  const eq = rest.indexOf("=");
  switch (qualifier) {
    case "label:":
      return eq === -1
        ? {facet: {kind: FacetRequest_Kind.LABEL_KEY, prefix: rest}}
        : {facet: {kind: FacetRequest_Kind.LABEL_VALUE, key: rest.slice(0, eq), prefix: rest.slice(eq + 1)}};
    case "annotation:":
      return eq === -1
        ? {facet: {kind: FacetRequest_Kind.ANNOTATION_KEY, prefix: rest}}
        : {facet: {kind: FacetRequest_Kind.ANNOTATION_VALUE, key: rest.slice(0, eq), prefix: rest.slice(eq + 1)}};
    case "column:":
      return columnRequest(token.startsWith("-"), rest, eq, columns);
    case "namespace:":
      return {facet: {kind: FacetRequest_Kind.NAMESPACE, prefix: rest}};
    default:
      return {static: []};
  }
}

const COLUMN_QUALIFIER: Suggestion = {value: "column:", description: "Filter by a column's value"};

function columnRequest(negated: boolean, rest: string, eq: number, columns: FilterColumn[]): ReturnType<typeof suggestionRequest> {
  const not = negated ? "-" : "";
  if (eq === -1) {
    const typed = rest.toLowerCase();
    return {
      static: columns
        .filter((c) => c.key.includes(typed) || c.name.toLowerCase().includes(typed))
        .map((c) => ({value: c.key, description: c.name.toLowerCase() === c.key ? undefined : c.name, word: `${not}column:${c.key}=`})),
    };
  }
  const key = rest.slice(0, eq);
  const cell = cellOf(key, columns);
  if (!cell) {
    return {static: [{value: `This list has no column ${key}`, note: true}]};
  }
  return {
    facet: {kind: FacetRequest_Kind.CELL, key: cell, prefix: rest.slice(eq + 1)},
    as: (r) => [
      ...facetSuggestions(r).map((s) =>
        // No value: what "has a value" is not.
        s.value === "" ? {...s, value: "(no value)", word: `${negated ? "" : "-"}column:${key} `} : {...s, word: `${not}column:${quoted(`${key}=${s.value}`)} `},
      ),
      ...restNotes(r),
    ],
  };
}

function restNotes(r: FacetResult | undefined): Suggestion[] {
  const {pending = 0, unavailable = 0, error = 0} = r?.rest ?? {};
  const rows = (n: number) => `${n} ${n === 1 ? "row" : "rows"}`;
  const notes = [];
  if (r?.truncated) {
    notes.push(r.values.length > 0 ? "More values: type the start of one" : "Too many different values to list");
  }
  if (pending > 0) {
    notes.push(`${rows(pending)} not loaded yet`);
  }
  if (unavailable + error > 0) {
    notes.push(`${rows(unavailable + error)} without a known value`);
  }
  return notes.map((value) => ({value, note: true}));
}

export function facetSuggestions(result: FacetResult | undefined): Suggestion[] {
  return (result?.values ?? []).map((v) => ({value: v.value, count: v.count}));
}
