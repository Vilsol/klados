import {describe, it, expect, vi, beforeEach} from "vitest";
import {render} from "@testing-library/svelte";

const {mockAddTab} = vi.hoisted(() => ({mockAddTab: vi.fn()}));

vi.mock("$lib/stores/bottom-panel.svelte", () => ({
  bottomPanelStore: {addTab: mockAddTab},
}));

import ContainerSquares from "$lib/components/ContainerSquares.svelte";
import {measureColumnWidth} from "$lib/components/autofit";

const podObj = {
  metadata: {name: "mypod", namespace: "default"},
  spec: {
    nodeName: "node-1",
    restartPolicy: "Always",
    initContainers: [{name: "init-a"}],
    containers: [{name: "app"}, {name: "sidecar"}],
    ephemeralContainers: [{name: "debug"}],
  },
  status: {
    phase: "Running",
    initContainerStatuses: [
      {name: "init-a", ready: false, restartCount: 0, state: {terminated: {exitCode: 0, reason: "Completed"}}},
    ],
    containerStatuses: [
      {name: "app", ready: true, restartCount: 0, state: {running: {startedAt: "2026-07-28T14:03:11Z"}}},
      {name: "sidecar", ready: true, restartCount: 2, state: {running: {startedAt: "2026-07-28T14:03:11Z"}}},
    ],
    ephemeralContainerStatuses: [
      {name: "debug", ready: false, restartCount: 0, state: {waiting: {reason: "ImagePullBackOff"}}},
    ],
  },
};

const props = {obj: podObj, ctxName: "ctx", gvr: "core.v1.pods"};

describe("ContainerSquares", () => {
  beforeEach(() => mockAddTab.mockClear());

  it("renders one button per container across all groups", () => {
    const {container} = render(ContainerSquares, {props});
    expect(container.querySelectorAll("button[data-container]")).toHaveLength(4);
  });

  it("applies the state class for each container", () => {
    const {container} = render(ContainerSquares, {props});
    const squares = [...container.querySelectorAll("button[data-container] > span")];
    expect(squares[0].className).toContain("border-state-healthy"); // init-a completed
    expect(squares[1].className).toContain("bg-state-healthy"); // app healthy
    expect(squares[3].className).toContain("border-destructive"); // debug blocked
  });

  it("emits the restart ring only for restarted containers", () => {
    const {container} = render(ContainerSquares, {props});
    const rings = [...container.querySelectorAll("button[data-container] > span")]
      .map((s) => (s as HTMLElement).style.outline);
    expect(rings[1]).toBe("");
    expect(rings[2]).not.toBe("");
    // The offset is what makes it read as a halo rather than a fat border.
    const restarted = container.querySelectorAll("button[data-container] > span")[2] as HTMLElement;
    expect(restarted.style.outlineOffset).toBe("2px");
  });

  it("renders a divider between groups but not at the ends", () => {
    const {container} = render(ContainerSquares, {props});
    expect(container.querySelectorAll("[data-divider]")).toHaveLength(2);
  });

  it("puts the tooltip on the title attribute", () => {
    const {container} = render(ContainerSquares, {props});
    const app = container.querySelector('button[data-container="app"]');
    expect(app?.getAttribute("title")).toContain("app\nrunning · ready");
  });

  // aria-label overrides title as the accessible name, so anything less than the
  // full tooltip means screen-reader users get strictly less than sighted users.
  it("gives the accessible name the whole tooltip, not a summary", () => {
    const {container} = render(ContainerSquares, {props});
    for (const button of container.querySelectorAll("button[data-container]")) {
      expect(button.getAttribute("aria-label")).toBe(button.getAttribute("title"));
    }
    const app = container.querySelector('button[data-container="app"]');
    expect(app?.getAttribute("aria-label")).toContain("app\nrunning · ready");
  });

  // focus-visible rather than the repo's bare focus:, because a 10px square is a
  // mouse-first target and a ring on every click would be noise.
  it("shows a focus ring for keyboard users", () => {
    const {container} = render(ContainerSquares, {props});
    const button = container.querySelector("button[data-container]") as HTMLElement;
    expect(button.className).toContain("focus-visible:ring-1");
    expect(button.className).toContain("focus-visible:ring-accent");
  });

  it("dims the strip while terminating", () => {
    const terminatingPod = {...podObj, metadata: {...podObj.metadata, deletionTimestamp: "2026-07-28T14:05:00Z"}};
    const {container} = render(ContainerSquares, {props: {...props, obj: terminatingPod}});
    expect((container.firstElementChild as HTMLElement).style.opacity).toBe("0.6");
  });

  // Suppression of row activation is asserted in ResourceList.svelte.test.ts,
  // which renders real rows -- standalone there is no ancestor to suppress.
  it("opens a logs tab for the clicked container", () => {
    const {container} = render(ContainerSquares, {props});
    const button = container.querySelector('button[data-container="sidecar"]') as HTMLButtonElement;
    button.dispatchEvent(new MouseEvent("click", {bubbles: true}));

    expect(mockAddTab).toHaveBeenCalledOnce();
    expect(mockAddTab.mock.calls[0][0]).toMatchObject({
      kind: "logs", container: "sidecar", ctxName: "ctx", namespace: "default", name: "mypod",
    });
  });

  it("publishes an autofit width hint", () => {
    const {container} = render(ContainerSquares, {props});
    // 4 squares x 19px + 2 dividers x 7px + 20px padding.
    expect(container.querySelector("[data-autofit-width]")?.getAttribute("data-autofit-width")).toBe("110");
  });

  // The hint only earns its keep if autoFit reads it. The strip clips itself, so
  // the scrollWidth autoFit would otherwise measure is the collapsed width.
  it("publishes a hint that measureColumnWidth actually picks up", () => {
    const {container} = render(ContainerSquares, {props});
    expect(measureColumnWidth([container])).toBe(110);
  });
});
