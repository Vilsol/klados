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
  const handlers = {onreorder: () => {}, onTogglePin: () => {}, onHideColumn: () => {}};

  it("lets columns be dragged, pinned and hidden where that is taken", async () => {
    const header = mount(handlers);
    expect(header.parentElement?.getAttribute("aria-describedby")).toBe("dnd-zone-active");
    expect(header.querySelector("[role=button]")?.className).toContain("cursor-grab");
    await openMenu(header);
    expect(screen.getByText("Sort ascending")).toBeTruthy();
    expect(screen.getByText("Auto-fit width")).toBeTruthy();
    expect(screen.getByText("Pin to left")).toBeTruthy();
    expect(screen.getByText("Hide column")).toBeTruthy();
  });

  it.each([
    ["with fixed columns", {...handlers, fixedColumns: true}],
    ["where nobody takes them", {}],
  ])("%s keeps sort and auto-fit but offers no drag, pin or hide", async (_, more) => {
    const header = mount(more);
    expect(header.parentElement?.getAttribute("aria-describedby")).toBe("dnd-zone-drag-disabled");
    expect(header.querySelector("[role=button]")?.className).not.toContain("cursor-grab");
    await openMenu(header);
    expect(screen.getByText("Sort ascending")).toBeTruthy();
    expect(screen.getByText("Auto-fit width")).toBeTruthy();
    expect(screen.queryByText("Pin to left")).toBeNull();
    expect(screen.queryByText("Hide column")).toBeNull();
  });

  it("gives a column its share of the space that is left", () => {
    const header = mount({visibleColumns: [{name: "Name", grow: 3}, {name: "Status"}]});
    expect((header.closest("[style*=grid-template-columns]") as HTMLElement).style.gridTemplateColumns).toContain("minmax(20px, 3fr) minmax(20px, 1fr)");
  });
});
