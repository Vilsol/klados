import {describe, it, expect, vi} from "vitest";
import {render, screen, waitFor, fireEvent} from "@testing-library/svelte";

vi.unmock("@wailsio/runtime");

type Batch = {events: {name: string; payloadJson: Uint8Array}[]};

const {streams, mockListForwards, mockStartForward} = vi.hoisted(() => ({
  streams: [] as {topics: string[]; push: (b: unknown) => void; signal: AbortSignal}[],
  mockListForwards: vi.fn(),
  mockStartForward: vi.fn(),
}));

// The real wails-runtime shim over a scripted EventService.Subscribe: every
// stream acks with an empty batch, then yields what the test emits.
vi.mock("$lib/transport/clients", () => {
  const enc = new TextEncoder();
  const dec = new TextDecoder();
  return {
    fromJsonBytes: (d: Uint8Array) => (d && d.length ? JSON.parse(dec.decode(d)) : null),
    toJsonBytes: (v: unknown) => enc.encode(JSON.stringify(v)),
    app: {openURL: () => Promise.resolve({})},
    events: {
      subscribe({topics}: {topics: string[]}, {signal}: {signal: AbortSignal}) {
        const queue: unknown[] = [{events: []}];
        let wake: (() => void) | null = null;
        streams.push({topics, signal, push: (b) => (queue.push(b), wake?.())});
        return (async function* () {
          while (!signal.aborted) {
            if (queue.length) {
              yield queue.shift() as Batch;
              continue;
            }
            await new Promise<void>((r) => {
              wake = r;
              signal.addEventListener("abort", () => r(), {once: true});
            });
          }
        })();
      },
    },
  };
});

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  ListAPIResources: vi.fn().mockResolvedValue([]),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/portforwardservice.js", () => ({
  ListForwards: mockListForwards,
  StartForward: mockStartForward,
  StopForward: vi.fn(),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({
  LogFrontend: vi.fn().mockResolvedValue(undefined),
}));
vi.mock("$lib/stores/capabilities.svelte.js", () => ({
  capabilitiesStore: {portForwarding: true, loaded: true},
}));
vi.mock("@klados/ui", async (orig) => ({...(await orig()), Combobox: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({
  GetPluginSidebarEntries: vi.fn().mockResolvedValue([]),
}));

import {Events} from "@wailsio/runtime";
import Sidebar from "$lib/components/Sidebar.svelte";
import PortForwardDialog from "$lib/components/PortForwardDialog.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {sessionStore} from "$lib/stores/session.svelte";

function emit(name: string, data: unknown) {
  const payloadJson = new TextEncoder().encode(JSON.stringify(data));
  for (const s of streams) {
    if (!s.signal.aborted && s.topics.includes(name)) {
      s.push({events: [{name, payloadJson}]});
    }
  }
}

const fwd = {
  id: "f1",
  contextName: "venus",
  namespace: "plex",
  targetKind: "pod",
  targetName: "sonarr-0",
  localPort: 33295,
  remotePort: 8989,
  enabled: true,
  status: "active",
};

describe("Sidebar port forwards over the real event shim", () => {
  it("lists a forward started while the sidebar and the page are mounted", async () => {
    sessionStore.sidebarCollapsed = false;
    mockListForwards.mockResolvedValue([]);
    clusterStore.connectionStatus = {venus: "connected"};
    clusterStore.activeContext = "venus";
    render(Sidebar);
    await waitFor(() => expect(screen.getByText("No active forwards")).toBeTruthy());
    await waitFor(() => expect(streams.some((s) => !s.signal.aborted && s.topics.includes("portforward:venus:updated"))).toBe(true));

    const offPage = Events.On("portforward:venus:updated", () => {});
    await new Promise((r) => setTimeout(r, 10));

    mockListForwards.mockResolvedValue([fwd]);
    emit("portforward:venus:updated", [{...fwd, status: "connecting"}]);
    emit("portforward:venus:updated", [fwd]);

    await waitFor(() => expect(screen.getByText("33295→sonarr-0")).toBeTruthy());
    offPage();
  });

  // The screenshot: page Active (it re-lists after its own start), sidebar
  // "No active forwards" (it waits for an updated event that never came).
  it("lists a forward started from the dialog even when its updated event is lost", async () => {
    sessionStore.sidebarCollapsed = false;
    mockListForwards.mockResolvedValue([]);
    mockStartForward.mockResolvedValue({...fwd, status: "connecting"});
    clusterStore.connectionStatus = {venus: "connected"};
    clusterStore.activeContext = "venus";
    render(Sidebar);
    await waitFor(() => expect(screen.getByText("No active forwards")).toBeTruthy());

    render(PortForwardDialog, {
      props: {onclose: () => {}, prefillContext: "venus", prefillNamespace: "plex", prefillTargetKind: "pod", prefillTarget: "sonarr-0", prefillRemotePort: 8989},
    });
    mockListForwards.mockResolvedValue([fwd]);
    await fireEvent.click(screen.getByText("Start"));
    await waitFor(() => expect(mockStartForward).toHaveBeenCalled());

    await waitFor(() => expect(screen.getByText("33295→sonarr-0")).toBeTruthy());
  });
});
