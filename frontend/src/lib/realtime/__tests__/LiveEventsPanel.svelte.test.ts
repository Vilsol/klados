// LiveEventsPanel's rendering cases: the events come from a scripted
// field-selected view.

import {fireEvent, render, screen} from "@testing-library/svelte";
import {afterEach, describe, expect, it, vi} from "vitest";
import {RealtimeClient} from "../client";
import LiveEventsPanel from "../components/detail/LiveEventsPanel.svelte";
import {FakeScheduler, FakeServer, tick} from "./fake";
import {FetchResponder, type Obj} from "./scripted-objects";
import {ScriptedView} from "./scripted-view";

vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {
    resolveOwnerGVR: vi.fn().mockReturnValue("core.v1.pods"),
  },
}));

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
});

const pulled: Obj = {
  type: "Normal",
  reason: "Pulled",
  message: 'Successfully pulled image "nginx"',
  count: 3,
  lastTimestamp: new Date(Date.now() - 600 * 1000).toISOString(),
  source: {component: "kubelet"},
  involvedObject: {uid: "abc-123"},
  metadata: {uid: "ev-1", name: "web.ev-1", namespace: "default", creationTimestamp: new Date().toISOString()},
};
const backOff: Obj = {
  type: "Warning",
  reason: "BackOff",
  message: "Back-off restarting failed container",
  count: 10,
  lastTimestamp: new Date(Date.now() - 60 * 1000).toISOString(),
  source: {component: "kubelet"},
  involvedObject: {uid: "abc-123"},
  metadata: {uid: "ev-2", name: "web.ev-2", namespace: "default"},
};

function single(extra: Record<string, unknown>): Obj {
  return {type: "Normal", involvedObject: {uid: "abc-123"}, lastTimestamp: new Date().toISOString(), metadata: {uid: "ev-1", name: "web.ev-1", namespace: "default"}, ...extra};
}

async function connect() {
  const server = new FakeServer();
  const client = new RealtimeClient({transport: server.transport, scheduler: new FakeScheduler(), random: () => 0.5});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome();
  await tick();
  return {client, session};
}

async function mount(events: Obj[], props: {namespace?: string; uid?: string; onopenresource?: (gvr: string, ns: string, name: string) => void} = {}) {
  const {client, session} = await connect();
  const r = render(LiveEventsPanel, {props: {ctxName: "ctx", namespace: props.namespace ?? "default", uid: props.uid ?? "abc-123", onopenresource: props.onopenresource, client}});
  await session.waitFor("openView");
  const open = session.of("openView")[0];
  const view = new ScriptedView(
    session,
    open?.viewId ?? 0,
    events.map((e) => ({uid: e.metadata.uid, name: e.metadata.name, namespace: e.metadata.namespace, version: 1n})),
  );
  const fetches = new FetchResponder(session, view);
  view.push();
  if (events.length > 0) {
    await session.waitFor("fetchObjects");
    fetches.answer(new Map(events.map((e) => [e.metadata.uid, {obj: e, version: 1n}])));
  }
  await tick();
  await tick();
  return {session, open, view, ...r};
}

describe("LiveEventsPanel", () => {
  it("renders the loading state until the view answers", async () => {
    const {client, session} = await connect();
    render(LiveEventsPanel, {props: {ctxName: "ctx", namespace: "default", uid: "abc-123", client}});
    await session.waitFor("openView");
    expect(screen.getByText("Loading events…")).toBeTruthy();
  });

  it("renders event rows", async () => {
    await mount([pulled, backOff]);
    expect(screen.getByText("Pulled")).toBeTruthy();
    expect(screen.getByText("BackOff")).toBeTruthy();
  });

  it("shows the empty state when the object has no events", async () => {
    await mount([]);
    expect(screen.getByText("No events found.")).toBeTruthy();
  });

  it("selects the events of a cluster-scoped object in every namespace", async () => {
    const {open} = await mount([], {namespace: "", uid: "cluster-uid"});
    expect(open?.query).toMatchObject({context: "ctx", gvr: "core.v1.events", namespaces: [], fieldSelector: "involvedObject.uid=cluster-uid"});
  });

  it("applies the amber tint to Warning rows only", async () => {
    await mount([pulled, backOff]);
    const rows = Array.from(document.querySelectorAll("tbody tr"));
    expect(rows.find((r) => r.textContent?.includes("BackOff"))?.className).toContain("bg-amber-500/5");
    expect(rows.find((r) => r.textContent?.includes("Pulled"))?.className).not.toContain("bg-amber-500/5");
  });

  it("sorts events by last seen, newest first", async () => {
    await mount([pulled, backOff]);
    const rows = Array.from(document.querySelectorAll("tbody tr"));
    expect(rows[0]?.textContent).toContain("BackOff");
    expect(rows[1]?.textContent).toContain("Pulled");
  });

  it("shows the First seen, Last seen and Source columns", async () => {
    await mount([pulled, backOff]);
    expect(screen.getByText("First seen")).toBeTruthy();
    expect(screen.getByText("Last seen")).toBeTruthy();
    expect(screen.getByText("Source")).toBeTruthy();
    expect(screen.getAllByText("kubelet").length).toBeGreaterThan(0);
  });

  it("filters to warnings only while the warnings chip is on", async () => {
    await mount([pulled, backOff]);
    await fireEvent.click(screen.getByRole("button", {name: /warnings/i}));
    expect(screen.queryByText("Pulled")).toBeNull();
    expect(screen.getByText("BackOff")).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", {name: /warnings/i}));
    expect(screen.getByText("Pulled")).toBeTruthy();
  });

  it("can show the others again when the last warning is gone", async () => {
    const {view} = await mount([pulled, backOff]);
    await fireEvent.click(screen.getByRole("button", {name: /warnings/i}));
    view.rows = view.rows.filter((r) => r.uid !== "ev-2");
    view.push();
    await tick();
    await tick();
    expect(screen.queryByText("BackOff")).toBeNull();
    await fireEvent.click(screen.getByRole("button", {name: "Warnings 0"}));
    expect(screen.getByText("Pulled")).toBeTruthy();
    expect(screen.queryByRole("button", {name: /warnings/i})).toBeNull();
  });

  it("links objects referenced in messages", async () => {
    const onopenresource = vi.fn();
    await mount([single({reason: "SuccessfulCreate", message: "Created pod: web-6d4cf56db6-x7k2p"})], {onopenresource});
    await fireEvent.click(screen.getByText("web-6d4cf56db6-x7k2p"));
    expect(onopenresource).toHaveBeenCalledWith("core.v1.pods", "default", "web-6d4cf56db6-x7k2p");
  });

  it("links cluster-scoped node references with an empty namespace", async () => {
    const onopenresource = vi.fn();
    await mount([single({reason: "Scheduled", message: "Successfully assigned default/web-abc to node-1"})], {onopenresource});
    await fireEvent.click(screen.getByText("node-1"));
    expect(onopenresource).toHaveBeenCalledWith("core.v1.nodes", "", "node-1");
  });

  it("links the related object", async () => {
    const onopenresource = vi.fn();
    await mount([single({reason: "Something", message: "A message", related: {kind: "Pod", apiVersion: "v1", name: "web-1", namespace: "default"}})], {onopenresource});
    await fireEvent.click(screen.getByText("Pod/web-1"));
    expect(onopenresource).toHaveBeenCalledWith("core.v1.pods", "default", "web-1");
  });
});
