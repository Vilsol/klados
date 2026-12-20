import {render} from "@testing-library/svelte";
import {describe, expect, it} from "vitest";
import {FIXTURE_NOW, VALUE_FIXTURES} from "../fixtures";
import Gallery from "../Gallery.svelte";
import Value from "../Value.svelte";

const TYPES = [
  "text",
  "badge",
  "time",
  "duration",
  "number",
  "quantity",
  "bool",
  "progress",
  "meter",
  "ref",
  "link",
  "chips",
  "labels",
  "icon",
  "image",
  "secret",
  "sparkline",
] as const;

const fixture = (id: string) => {
  const f = VALUE_FIXTURES.find((x) => x.id === id);
  if (!f) {
    throw new Error(`no fixture ${id}`);
  }
  return f;
};

describe("value states (PLUGIN_UI.md 4.2)", () => {
  it("has a fixture for every value type in every state", () => {
    for (const t of TYPES) {
      for (const s of ["pending", "error", "unavailable", "empty", "stale"]) {
        expect(fixture(`${t}@${s}`).value).toMatchObject({t, state: s});
      }
    }
  });

  for (const t of TYPES) {
    describe(t, () => {
      it("pending: a shimmer named Loading, busy", () => {
        const {getByRole, container} = render(Value, {value: fixture(`${t}@pending`).value, now: FIXTURE_NOW});
        const mark = getByRole("img", {name: "Loading"});
        expect(mark.getAttribute("aria-busy")).toBe("true");
        expect(mark.className).toContain("motion-safe:animate-pulse");
        expect(container.querySelectorAll("[data-value-state]")).toHaveLength(1);
      });

      it("error: ! in the error tone, the error as description", () => {
        const {getByRole} = render(Value, {value: fixture(`${t}@error`).value, now: FIXTURE_NOW});
        const mark = getByRole("img", {name: "Error", description: "no such key: status.phase"});
        expect(mark.textContent).toBe("!");
        expect(mark.className).toContain("text-destructive");
      });

      it("unavailable: a muted dash, the reason as text", () => {
        const {container} = render(Value, {value: fixture(`${t}@unavailable`).value, now: FIXTURE_NOW});
        const mark = container.querySelector<HTMLElement>("[data-value-state=unavailable]");
        expect(mark?.className).toContain("text-muted");
        expect(mark?.title).toBe("Plugin cert-manager-ui is disabled");
        expect(mark?.textContent).toBe("—Not available: Plugin cert-manager-ui is disabled");
      });

      it("empty: the empty text, muted", () => {
        const {container} = render(Value, {value: fixture(`${t}@empty`).value, now: FIXTURE_NOW});
        const mark = container.querySelector<HTMLElement>("[data-value-state=empty]");
        expect(mark?.className).toContain("text-muted");
        expect(mark?.textContent).toBe(t === "text" ? "none" : "—");
      });

      it("stale: the value, an updating dot and the description updating", () => {
        const stale = render(Value, {value: fixture(`${t}@stale`).value, now: FIXTURE_NOW, name: fixture(`${t}@stale`).name, points: fixture(`${t}@stale`).points});
        const wrap = stale.container.querySelector<HTMLElement>("[data-value-state=stale]");
        const id = wrap?.getAttribute("aria-describedby") ?? "";
        expect(stale.container.querySelector(`[id="${id}"]`)?.textContent).toBe("updating");
        const fresh = render(Value, {value: {...fixture(`${t}@stale`).value, state: undefined}, now: FIXTURE_NOW, name: fixture(`${t}@stale`).name, points: fixture(`${t}@stale`).points});
        expect(wrap?.firstElementChild?.outerHTML).toBe(fresh.container.firstElementChild?.outerHTML);
      });
    });
  }
});

describe("gallery", () => {
  it("draws every fixture", () => {
    const {container} = render(Gallery, {});
    const drawn = [...container.querySelectorAll("[data-fixture]")].map((el) => el.getAttribute("data-fixture"));
    expect(drawn).toEqual(VALUE_FIXTURES.map((f) => f.id));
    for (const el of container.querySelectorAll("[data-fixture]")) {
      expect(el.innerHTML.trim(), el.getAttribute("data-fixture") ?? "").not.toBe("");
    }
  });
});
