import {afterEach, describe, expect, it} from "vitest";
import {cleanup, fireEvent, render, screen} from "@testing-library/svelte";
import {createRawSnippet} from "svelte";
import DataTable from "$lib/components/DataTable.svelte";

const cell = createRawSnippet(() => ({render: () => "<span>x</span>"}));

function mount(props: Record<string, unknown> = {}) {
  render(DataTable, {props: {items: [{}], visibleColumns: [{name: "Name"}, {name: "Status"}], cell, ...props}});
  const header = document.querySelector<HTMLElement>('[data-header-col="Status"]');
  if (!header) {
    throw new Error("no Status header");
  }
  return header;
}

async function openMenu(header: HTMLElement) {
  await fireEvent.contextMenu(header.querySelector("[role=button]") as HTMLElement);
}

afterEach(() => cleanup());

describe("DataTable column controls", () => {
  it("by default lets columns be dragged, pinned and hidden", async () => {
    const header = mount();
    expect(header.parentElement?.getAttribute("aria-describedby")).toBe("dnd-zone-active");
    expect(header.querySelector("[role=button]")?.className).toContain("cursor-grab");
    await openMenu(header);
    expect(screen.getByText("Sort ascending")).toBeTruthy();
    expect(screen.getByText("Auto-fit width")).toBeTruthy();
    expect(screen.getByText("Pin to left")).toBeTruthy();
    expect(screen.getByText("Hide column")).toBeTruthy();
  });

  it("with fixed columns keeps sort and auto-fit but offers no drag, pin or hide", async () => {
    const header = mount({fixedColumns: true});
    expect(header.parentElement?.getAttribute("aria-describedby")).toBe("dnd-zone-drag-disabled");
    expect(header.querySelector("[role=button]")?.className).not.toContain("cursor-grab");
    await openMenu(header);
    expect(screen.getByText("Sort ascending")).toBeTruthy();
    expect(screen.getByText("Auto-fit width")).toBeTruthy();
    expect(screen.queryByText("Pin to left")).toBeNull();
    expect(screen.queryByText("Hide column")).toBeNull();
  });
});
