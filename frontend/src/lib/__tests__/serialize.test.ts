import {describe, it, expect} from "vitest";
import {savedFilterToQuery} from "$lib/search/serialize";
import cases from "../../../../testdata/search/cases.json" with {type: "json"};

describe("savedFilterToQuery", () => {
  for (const {filter, query} of cases.saved) {
    it(JSON.stringify(query), () => expect(savedFilterToQuery(filter as Parameters<typeof savedFilterToQuery>[0])).toBe(query));
  }
});
