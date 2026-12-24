import type {SavedFilter} from "$lib/stores/preferences.svelte";
import {quoted} from "./parser";

/** The query of a saved filter, as Saved of internal/ui/search writes it: testdata/search/cases.json has what both give. */
export function savedFilterToQuery(filter: SavedFilter): string {
  const words = (qualifier: string, of: Record<string, string> = {}) =>
    Object.keys(of)
      .sort()
      .map((key) => `${qualifier}:${quoted(`${key}=${of[key]}`)}`);
  return [...words("l", filter.labels), ...words("ann", filter.annotations), filter.search].filter(Boolean).join(" ");
}
