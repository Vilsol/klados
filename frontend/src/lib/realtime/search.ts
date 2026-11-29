// SmartSearch terms as a server-side Filter, and its suggestions as Facets
// requests (section 6.7). Semantics match frontend/src/lib/search/filter.ts.

import type {MessageInitShape} from "@bufbuild/protobuf";
import {FacetRequest_Kind, type FacetResult, FilterTerm_Field, type FilterTermSchema} from "../../gen/klados/v1/realtime_pb";
import {getSuggestions, type Suggestion} from "../search/autocomplete";
import type {SearchTerm} from "../search/parser";
import type {FacetRequestInit} from "./client";

export type FilterTermInit = MessageInitShape<typeof FilterTermSchema>;

const FIELDS: Record<string, FilterTerm_Field> = {
  text: FilterTerm_Field.NAME,
  phrase: FilterTerm_Field.NAME,
  name: FilterTerm_Field.NAME,
  namespace: FilterTerm_Field.NAMESPACE,
  label: FilterTerm_Field.LABEL,
  annotation: FilterTerm_Field.ANNOTATION,
};

/** Terms the client filter would ignore (unknown types match everything) are left out. */
export function filterTerms(terms: SearchTerm[]): FilterTermInit[] {
  const out: FilterTermInit[] = [];
  for (const t of terms) {
    const field = FIELDS[t.type];
    if (field !== undefined) {
      out.push({field, value: t.value, negated: t.negated});
    }
  }
  return out;
}

const ALIASES: Record<string, string> = {"l:": "label:", "ann:": "annotation:", "n:": "name:", "ns:": "namespace:"};

/**
 * What the token under the cursor needs: static qualifier suggestions, or one
 * facet request whose answer becomes the suggestions.
 */
export function suggestionRequest(input: string): {static: Suggestion[]} | {facet: FacetRequestInit} {
  const token = input.slice(input.lastIndexOf(" ") + 1);
  const stripped = token.startsWith("-") ? token.slice(1) : token;
  const colon = stripped.indexOf(":");
  if (colon === -1) {
    return {static: getSuggestions(input, input.length, [])};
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
    case "namespace:":
      return {facet: {kind: FacetRequest_Kind.NAMESPACE, prefix: rest}};
    default:
      return {static: []};
  }
}

export function facetSuggestions(result: FacetResult | undefined): Suggestion[] {
  return (result?.values ?? []).map((v) => ({value: v.value, count: v.count}));
}
