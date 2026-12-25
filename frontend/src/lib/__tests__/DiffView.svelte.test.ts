import {describe, expect, it} from "vitest";
import {render} from "@testing-library/svelte";
import {DiffView} from "@klados/ui";

const lines = (changed: string) => Array.from({length: 60}, (_, i) => (i === 40 ? changed : `line${i}: x`)).join("\n");

describe("DiffView", () => {
  it.each(["split", "unified"] as const)("shows the one line that changed and folds the others (%s)", (mode) => {
    const {container} = render(DiffView, {original: lines("image: a:1"), modified: lines("image: a:2"), mode});
    expect(container.textContent).toContain("image: a:2");
    expect(container.textContent).not.toContain("line3: x");
    expect(container.querySelector(".cm-collapsedLines")).not.toBeNull();
  });
});
