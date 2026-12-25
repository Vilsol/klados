import {fireEvent, render, screen} from "@testing-library/svelte";
import {beforeEach, describe, expect, it, vi} from "vitest";
import type {EventItem, SeenEvent} from "$lib/event/event-types";

const resolveOwnerGVR = vi.hoisted(() => vi.fn());
vi.mock("$lib/stores/cluster.svelte", () => ({clusterStore: {resolveOwnerGVR}}));

import EventDetailPanel from "../EventDetailPanel.svelte";

const now = Date.parse("2026-04-15T10:05:00Z");
const seen: SeenEvent = {
  severity: "Warning", reason: "BackOff", kind: "Pod", name: "web-1", message: "back-off 5m", count: 3, first: now - 600_000, last: now - 60_000, grouped: false,
};
const event: EventItem = {
  metadata: {uid: "u1", name: "ev1", namespace: "default"},
  involvedObject: {kind: "Pod", name: "web-1", namespace: "default", uid: "p1", apiVersion: "v1"},
  source: {component: "kubelet", host: "node-1"},
  reportingComponent: "kubelet",
};

describe("EventDetailPanel", () => {
  beforeEach(() => resolveOwnerGVR.mockReset().mockReturnValue("core.v1.pods"));

  it("shows what the row had, before the event is read", () => {
    render(EventDetailPanel, {seen, now});
    for (const text of ["Warning", "BackOff", "3", "10m ago", "back-off 5m"]) {
      expect(screen.getAllByText(text).length).toBeGreaterThan(0);
    }
    expect(screen.getByTestId<HTMLButtonElement>("involved-object-card").disabled).toBe(true);
  });

  it("opens the object that the event is about", async () => {
    const onOpenInvolvedObject = vi.fn();
    render(EventDetailPanel, {seen, event, now, onOpenInvolvedObject});
    expect(screen.getByText("kubelet @ node-1")).toBeTruthy();
    await fireEvent.click(screen.getByTestId("involved-object-card"));
    expect(onOpenInvolvedObject).toHaveBeenCalledWith(event.involvedObject, "core.v1.pods");
  });

  it("does not open one of a kind that klados does not know", () => {
    resolveOwnerGVR.mockReturnValue(null);
    render(EventDetailPanel, {seen, event, now, onOpenInvolvedObject: vi.fn()});
    expect(screen.getByTestId<HTMLButtonElement>("involved-object-card").disabled).toBe(true);
  });

  it("shows the YAML", async () => {
    const {container} = render(EventDetailPanel, {seen, event, now});
    await fireEvent.click(screen.getByText("YAML"));
    expect(container.textContent).toContain("ev1");
  });

  it("says that it is a group, and that the event is gone", () => {
    render(EventDetailPanel, {seen: {...seen, grouped: true, count: 9}, event, gone: true, now});
    expect(screen.getByText(/Grouped: 9 occurrences/)).toBeTruthy();
    expect(screen.getByText(/forgotten this event/)).toBeTruthy();
  });
});
