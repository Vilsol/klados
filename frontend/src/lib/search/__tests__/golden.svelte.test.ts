import {create} from "@bufbuild/protobuf";
import {fireEvent, render, waitFor} from "@testing-library/svelte";
import {tick} from "svelte";
import {describe, expect, it, vi} from "vitest";
import SmartSearch from "$lib/components/SmartSearch.svelte";
import cases from "../../../../../testdata/search/cases.json" with {type: "json"};
import {FacetRequest_Kind, FacetResultSchema, FilterTerm_Field} from "../../../gen/klados/v1/realtime_pb";
import {type FilterTermInit, filterColumns, filterTerms, suggestionRequest} from "../../realtime/search";
import {parseSearch} from "../parser";

const not = (negated?: boolean) => (negated ? "-" : "");
const columns = filterColumns(cases.columns as Parameters<typeof filterColumns>[0]);
const said = (t: FilterTermInit) =>
  `${not(t.negated)}${FilterTerm_Field[t.field ?? 0]} ${t.field === FilterTerm_Field.CELL ? `${t.key}: ${t.values?.join(" | ")}` : t.value}`;
const short = (s: string) => (s.length > 60 ? `${s.slice(0, 60)}…` : s);

describe("what a query says", () => {
  for (const c of cases.queries) {
    const input = "times" in c ? c.input.repeat(c.times ?? 1) : c.input;
    it(JSON.stringify(short(input)), () => {
      const terms = parseSearch(input);
      const want = "times" in c ? c.terms.map(() => `text ${input}`) : c.terms;
      expect(terms.map((t) => `${not(t.negated)}${t.type} ${t.value}`)).toEqual(want);
      if (!("times" in c)) {
        expect(filterTerms(terms, columns).map(said)).toEqual(c.sent);
      }
    });
  }
});

describe("what is offered", () => {
  for (const c of cases.suggest) {
    it(JSON.stringify(c.text), () => {
      const got = suggestionRequest(c.text, columns);
      if ("facet" in got) {
        expect({...got.facet, kind: FacetRequest_Kind[got.facet.kind ?? 0]}).toEqual(c.ask);
      } else {
        expect(got.static.map((s) => s.value)).toEqual(c.words);
      }
    });
  }
});

describe("the values of a column", () => {
  for (const c of cases.values) {
    it(JSON.stringify(c.text), () => {
      const got = suggestionRequest(c.text, columns);
      const offers = "facet" in got && got.as ? got.as(create(FacetResultSchema, c.got)) : [];
      expect(offers.map((o) => (o.note ? o.value : `${o.value} ${o.count}`))).toEqual(c.offers);
      expect(offers.filter((o) => !o.note).map((o) => o.word)).toEqual(c.become);
    });
  }
});

describe("the box", () => {
  for (const c of cases.box) {
    const {value, type, choose, remove} = c as {value: string; type?: string; choose?: string; remove?: number};
    it(JSON.stringify([value, type, choose, remove]), async () => {
      const {container} = render(SmartSearch, {
        items: [],
        value,
        suggest: vi.fn(async () => (choose === undefined ? [] : [{value: choose}])),
      });
      const input = container.querySelector("input") as HTMLInputElement;
      input.focus();
      if (type !== undefined) {
        await fireEvent.input(input, {target: {value: type}});
      }
      if (choose !== undefined) {
        await waitFor(() => expect(container.querySelector("[role=option]")).not.toBeNull());
        await fireEvent.keyDown(input, {key: "Enter"});
      }
      if (remove !== undefined) {
        await fireEvent.click(container.querySelectorAll("span.inline-flex button")[remove]);
      }
      await tick();
      const words = [...container.querySelectorAll("span.inline-flex")].map((e) => e.firstChild?.textContent?.trim());
      expect({words, text: input.value}).toEqual({words: c.words, text: c.text});
    });
  }
});
