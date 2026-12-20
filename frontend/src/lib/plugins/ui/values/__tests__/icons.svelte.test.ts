import {render} from "@testing-library/svelte";
import {describe, expect, it} from "vitest";
import Icon from "../Icon.svelte";
import {ICONS} from "../icons";

import schema from "../../../../../../../schemas/ui.v1.json";

describe("icon set", () => {
  it("holds exactly the schema's icon names (regenerate with mise run generate:plugin-types)", () => {
    expect(Object.keys(ICONS).sort()).toEqual([...schema.$defs.Icon.enum].sort());
    for (const [name, body] of Object.entries(ICONS)) {
      expect(body, name).toMatch(/^(<(path|circle|rect|line|polyline|polygon|ellipse)( [a-z0-9-]+="[^"<]*")+\/>)+$/);
    }
  });

  it("draws a named icon as an image, an unnamed one as decoration", () => {
    const named = render(Icon, {name: "lock", label: "Locked", size: "m"});
    const svg = named.getByRole("img", {name: "Locked"});
    expect(svg.getAttribute("width")).toBe("16");
    expect([...svg.children].map((c) => [c.tagName, c.namespaceURI])).toEqual([
      ["rect", "http://www.w3.org/2000/svg"],
      ["path", "http://www.w3.org/2000/svg"],
    ]);
    named.unmount();
    const plain = render(Icon, {name: "lock"});
    expect(plain.container.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true");
    expect(plain.queryByRole("img")).toBeNull();
  });

  it("draws a name it lacks as a labelled placeholder", () => {
    const {getByRole} = render(Icon, {name: "rocket", label: "Launch"});
    const box = getByRole("img", {name: "Launch"});
    expect(box.tagName).toBe("SPAN");
    expect(box.getAttribute("data-icon-missing")).toBe("rocket");
    expect(box.title).toBe("Icon “rocket” is not in this renderer's set");
  });
});
