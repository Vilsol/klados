import {fireEvent, render, screen} from "@testing-library/svelte";
import {beforeEach, describe, expect, it, vi} from "vitest";
import type {Timeline, TimeRange} from "$lib/event/event-timeline";
import EventSeverityTimeline from "../EventSeverityTimeline.svelte";

const noon = new Date(2026, 10, 1, 12).getTime();
const MINUTE = 60_000;
/** Ten minutes until noon, 10 px each. */
const timeline: Timeline = {
  from: noon - 10 * MINUTE,
  step: MINUTE,
  oldest: noon - 8 * MINUTE,
  bins: Array.from({length: 10}, (_, i) => ({warnings: i === 4 ? 1 : 0, normal: i > 1 ? 2 : 0, all: i > 1 ? 4 : 0})),
  most: 4,
  ticks: [{at: 5, label: "11:55"}],
};
const range = (from: number, to: number): TimeRange => ({from: timeline.from + from * MINUTE, to: timeline.from + to * MINUTE});

function show(selectedWindow: TimeRange | null = null, props: object = {}) {
  const onBrush = vi.fn();
  const view = render(EventSeverityTimeline, {timeline, now: noon, selectedWindow, since: "Back to 11:52", onBrush, ...props});
  const bars = screen.getByRole("slider");
  const drag = async (from: number, to: number) => {
    await fireEvent.mouseDown(bars, {clientX: from, button: 0});
    await fireEvent.mouseMove(window, {clientX: to});
    await fireEvent.mouseUp(window, {clientX: to});
  };
  return {...view, onBrush, bars, drag};
}

beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue(DOMRect.fromRect({width: 100, height: 40}));
});

describe("EventSeverityTimeline", () => {
  it("has a bar for each step with events, the times below and the words above", () => {
    const {container} = show();
    expect(container.querySelectorAll("[data-bucket]")).toHaveLength(8);
    expect(container.querySelector<HTMLElement>("[data-unknown]")?.style.width).toBe("20%");
    expect(container.textContent).toContain("11:55");
    expect(container.textContent).toContain("Back to 11:52");
  });

  it("chooses a range when the button is released, and a step with a click", async () => {
    const {onBrush, drag, bars} = show();
    await fireEvent.mouseDown(bars, {clientX: 25, button: 0});
    await fireEvent.mouseMove(window, {clientX: 45});
    expect(onBrush).not.toHaveBeenCalled();
    expect(bars.getAttribute("aria-valuetext")).toBe("11:52 to 11:55: 1 warning, 6 normal");
    await fireEvent.mouseUp(window, {clientX: 45});
    expect(onBrush).toHaveBeenCalledExactlyOnceWith(range(2, 5));
    await drag(75, 75);
    expect(onBrush).toHaveBeenLastCalledWith(range(7, 8));
  });

  it("moves an end of the range, or the whole of it", async () => {
    const {onBrush, drag} = show(range(2, 5));
    await drag(51, 65);
    expect(onBrush).toHaveBeenLastCalledWith(range(2, 7));
    await drag(19, 5);
    expect(onBrush).toHaveBeenLastCalledWith(range(0, 5));
    await drag(35, 99);
    expect(onBrush).toHaveBeenLastCalledWith(range(7, 10));
    await drag(35, 35);
    expect(onBrush).toHaveBeenLastCalledWith(range(3, 4));
  });

  it("is used with the keyboard", async () => {
    const ondone = vi.fn();
    const {onBrush, bars, rerender} = show(null, {ondone});
    const press = async (key: string, shiftKey = false) => {
      await fireEvent.keyDown(bars, {key, shiftKey});
      await rerender({selectedWindow: onBrush.mock.lastCall?.[0]});
      return onBrush.mock.lastCall?.[0];
    };
    expect(await press("ArrowLeft")).toEqual(range(9, 10));
    expect(await press("ArrowLeft")).toEqual(range(8, 9));
    expect(await press("ArrowLeft", true)).toEqual(range(7, 9));
    expect(await press("Home")).toEqual(range(0, 1));
    expect(await press("End", true)).toEqual(range(0, 10));
    expect(await press("Escape")).toBeNull();
    await fireEvent.keyDown(bars, {key: "Enter"});
    expect(ondone).toHaveBeenCalled();
  });

  it("takes the range back with its button", async () => {
    const {onBrush} = show(range(2, 5));
    await fireEvent.click(screen.getByTestId("clear-window"));
    expect(onBrush).toHaveBeenCalledExactlyOnceWith(null);
  });
});
