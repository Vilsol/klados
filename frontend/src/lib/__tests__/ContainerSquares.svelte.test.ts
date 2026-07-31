import {describe, it, expect, vi, beforeEach} from "vitest";
import {render} from "@testing-library/svelte";

const {mockAddTab} = vi.hoisted(() => ({mockAddTab: vi.fn()}));

vi.mock("$lib/stores/bottom-panel.svelte", () => ({
  bottomPanelStore: {addTab: mockAddTab},
}));

import ContainerSquares from "$lib/components/ContainerSquares.svelte";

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
      .map((s) => (s as HTMLElement).style.boxShadow);
    expect(rings[1]).toBe("");
    expect(rings[2]).not.toBe("");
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

  it("dims the strip while terminating", () => {
    const terminatingPod = {...podObj, metadata: {...podObj.metadata, deletionTimestamp: "2026-07-28T14:05:00Z"}};
    const {container} = render(ContainerSquares, {props: {...props, obj: terminatingPod}});
    expect((container.firstElementChild as HTMLElement).style.opacity).toBe("0.6");
  });

  it("opens a logs tab for the clicked container without propagating", () => {
    const {container} = render(ContainerSquares, {props});
    const button = container.querySelector('button[data-container="sidecar"]') as HTMLButtonElement;
    // Svelte delegates click, so a native ancestor listener would fire during
    // the real bubble before the delegated handler runs. The row's own onclick
    // is a Svelte handler, and Svelte's parent walk breaks on cancelBubble --
    // so stopPropagation being called is what actually keeps the row from
    // navigating.
    const event = new MouseEvent("click", {bubbles: true});
    const stopPropagation = vi.spyOn(event, "stopPropagation");
    button.dispatchEvent(event);

    expect(mockAddTab).toHaveBeenCalledOnce();
    expect(mockAddTab.mock.calls[0][0]).toMatchObject({
      kind: "logs", container: "sidecar", ctxName: "ctx", namespace: "default", name: "mypod",
    });
    expect(stopPropagation).toHaveBeenCalled();
  });

  it("publishes an autofit width hint", () => {
    const {container} = render(ContainerSquares, {props});
    expect(container.querySelector("[data-autofit-width]")?.getAttribute("data-autofit-width")).toBe("76");
  });
});
