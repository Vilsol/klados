import {fireEvent, render, screen} from "@testing-library/svelte";
import {create} from "@bufbuild/protobuf";
import {describe, expect, it, vi} from "vitest";
import {ALL_EVENTS, type EventsFilter} from "$lib/event/event-stream.svelte";
import {EventsAnswerSchema} from "../../../../gen/klados/v1/eventspage_pb";
import EventToolbar from "../EventToolbar.svelte";

const answer = create(EventsAnswerSchema, {
  total: 1200,
  warnings: 1,
  all: 1200,
  kinds: [{value: "Pod", count: 1200}],
  reasons: [{value: "BackOff", count: 3}],
});

function toolbar(filter: Partial<EventsFilter> = {}, props: object = {}) {
  const onchange = vi.fn();
  render(EventToolbar, {
    filter: {...ALL_EVENTS, ...filter},
    answer,
    onchange,
    above: 0,
    onJumpToLatest: vi.fn(),
    columnMenuOpen: false,
    onColumnMenuToggle: vi.fn(),
    now: Date.now(),
    ...props,
  });
  return onchange;
}

describe("EventToolbar", () => {
  it("asks for warnings, normal events, a text and groups", async () => {
    const onchange = toolbar({reasons: ["BackOff"]});
    await fireEvent.click(screen.getByRole("button", {name: "Warning"}));
    expect(onchange).toHaveBeenLastCalledWith({...ALL_EVENTS, reasons: ["BackOff"], hideWarnings: true});
    await fireEvent.click(screen.getByRole("button", {name: "Normal"}));
    expect(onchange).toHaveBeenLastCalledWith({...ALL_EVENTS, reasons: ["BackOff"], hideNormal: true});
    await fireEvent.input(screen.getByPlaceholderText(/Search message/), {target: {value: "web"}});
    expect(onchange).toHaveBeenLastCalledWith({...ALL_EVENTS, reasons: ["BackOff"], text: "web"});
    await fireEvent.click(screen.getByTestId("grouped-toggle"));
    expect(onchange).toHaveBeenLastCalledWith({...ALL_EVENTS, reasons: ["BackOff"], grouped: true});
  });

  it("takes a chosen range back", async () => {
    const at = new Date(2026, 10, 1, 12).getTime();
    const onchange = toolbar({from: at, to: at + 120_000}, {now: at});
    expect(screen.getByTestId("time-window-chip").textContent).toContain("12:00 to 12:02");
    await fireEvent.click(screen.getByTestId("time-window-chip"));
    expect(onchange).toHaveBeenLastCalledWith(ALL_EVENTS);
  });

  it("says how many events there are, and how many the filter leaves", () => {
    toolbar();
    expect(screen.getByTestId("events-count").textContent).toBe("1,200 events · 1 warning");
  });

  it("says how many of all are left", () => {
    toolbar({text: "x"}, {answer: create(EventsAnswerSchema, {total: 2, warnings: 0, all: 1200})});
    expect(screen.getByTestId("events-count").textContent).toBe("2 of 1,200 events · 0 warnings");
  });

  it("goes to the latest event when it shows others", async () => {
    const onJumpToLatest = vi.fn();
    toolbar({}, {above: 12, onJumpToLatest});
    expect(screen.getByTestId("paused").textContent).toBe("Paused, 12 above");
    await fireEvent.click(screen.getByTestId("jump-to-latest"));
    expect(onJumpToLatest).toHaveBeenCalled();
  });

  it("follows what comes otherwise", () => {
    toolbar();
    expect(screen.queryByTestId("jump-to-latest")).toBeNull();
  });
});
