import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, screen, fireEvent, waitFor, cleanup} from "@testing-library/svelte";
import {parse} from "yaml";
import type {DescriptorDef} from "$lib/registry/index";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  UpdateResource: vi.fn().mockResolvedValue(null),
  GetResource: vi.fn().mockResolvedValue(null),
  GetResourceRaw: vi.fn().mockResolvedValue(null),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/schemaservice.js", () => ({
  GetSchema: vi.fn().mockResolvedValue({}),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/drainservice.js", () => ({
  IsActive: vi.fn().mockResolvedValue(false),
  ListActive: vi.fn().mockResolvedValue([]),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/windowservice.js", () => ({
  OpenPanelWindow: vi.fn().mockResolvedValue(undefined),
  ClosePanelWindow: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  GetCapabilities: vi.fn(() => new Promise(() => {})),
}));

vi.mock("$lib/components/panels/LogsPanel.svelte", () => ({default: vi.fn()}));
vi.mock("$lib/components/panels/TerminalPanel.svelte", () => ({default: vi.fn()}));
vi.mock("$lib/components/panels/AggregateLogsPanel.svelte", () => ({default: vi.fn()}));

import ResourceDetail from "$lib/components/ResourceDetail.svelte";
import LiveDetailHarness from "./stubs/LiveDetailHarness.svelte";
import BottomPanel from "$lib/components/BottomPanel.svelte";
import {GetResourceRaw} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
import {capabilitiesStore} from "$lib/stores/capabilities.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";
import {exportText} from "$lib/utils/download";

const cm = {
  apiVersion: "v1",
  kind: "ConfigMap",
  metadata: {name: "cm", namespace: "default", resourceVersion: "1"},
  data: {key: "value"},
};

const descriptor: DescriptorDef = {
  group: "",
  version: "v1",
  resource: "configmaps",
  kind: "ConfigMap",
  gvr: "core.v1.configmaps",
  columns: [],
  overviewFields: [],
  detailPanels: ["yaml"],
  actions: [],
};

const fetchMock = vi.fn();

function lastSave(): {url: URL; body: string} {
  const [url, init] = fetchMock.mock.calls.at(-1) ?? [];
  expect(init?.method).toBe("POST");
  return {url: new URL(url), body: init.body};
}

function captureAnchors(): {href: string; download: string}[] {
  const clicked: {href: string; download: string}[] = [];
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    clicked.push({href: this.href, download: this.download});
  });
  return clicked;
}

beforeEach(() => {
  vi.stubGlobal("fetch", fetchMock);
  fetchMock.mockReset();
  fetchMock.mockResolvedValue(new Response(JSON.stringify({path: "/home/me/out"}), {status: 200}));
  notificationStore.notifications = [];
  capabilitiesStore.nativeDialogs = true;
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  bottomPanelStore.tabs = [];
});

describe("exports in the desktop app go through the native save dialog", () => {
  it("single-object YAML export from the detail view", async () => {
    vi.mocked(GetResourceRaw).mockResolvedValueOnce(cm);
    render(LiveDetailHarness, {
      props: {component: ResourceDetail, childProps: {obj: cm, descriptor, ctxName: "ctx", gvr: "core.v1.configmaps", namespace: "default", name: "cm"}},
    });
    await fireEvent.click(await screen.findByText("Export"));

    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    const {url, body} = lastSave();
    expect(url.pathname).toBe("/save/text");
    expect(url.searchParams.get("filename")).toBe("cm.yaml");
    expect(parse(body).data).toEqual({key: "value"});
    await waitFor(() =>
      expect(notificationStore.notifications.some((n) => n.message.includes("/home/me/out"))).toBe(true),
    );
  });

  it("single-object YAML export from a bottom-panel tab", async () => {
    vi.mocked(GetResourceRaw).mockResolvedValueOnce(cm);
    bottomPanelStore.addTab({
      kind: "yaml",
      resourceKind: "ConfigMap",
      resourceName: "cm",
      ctxName: "ctx",
      gvr: "core.v1.configmaps",
      namespace: "default",
      name: "cm",
      obj: cm,
    });
    render(BottomPanel);
    await fireEvent.click(await screen.findByText("Export"));

    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    expect(lastSave().url.searchParams.get("filename")).toBe("cm.yaml");
  });

  it("reports a failed save", async () => {
    fetchMock.mockResolvedValue(new Response("disk full", {status: 500}));
    await exportText("cm.yaml", "data: {}\n");

    expect(notificationStore.notifications.some((n) => n.type === "error" && n.details?.includes("disk full"))).toBe(true);
  });

  it("says nothing when the dialog is cancelled", async () => {
    fetchMock.mockResolvedValue(new Response(null, {status: 204}));
    await exportText("cm.yaml", "data: {}\n");

    expect(fetchMock).toHaveBeenCalled();
    expect(notificationStore.notifications).toEqual([]);
  });
});

describe("exports in a browser download as files", () => {
  it("a text export downloads the content with its filename", async () => {
    capabilitiesStore.nativeDialogs = false;
    const clicked = captureAnchors();

    await exportText("cm.yaml", "data: {}\n");

    expect(fetchMock).not.toHaveBeenCalled();
    expect(clicked).toHaveLength(1);
    expect(clicked[0].href).toMatch(/^blob:/);
    expect(clicked[0].download).toBe("cm.yaml");
  });

  it("single-object export downloads in a browser", async () => {
    capabilitiesStore.nativeDialogs = false;
    const clicked = captureAnchors();
    vi.mocked(GetResourceRaw).mockResolvedValueOnce(cm);
    render(LiveDetailHarness, {
      props: {component: ResourceDetail, childProps: {obj: cm, descriptor, ctxName: "ctx", gvr: "core.v1.configmaps", namespace: "default", name: "cm"}},
    });
    await fireEvent.click(await screen.findByText("Export"));

    // The toolbar asks what the user may do, and nothing is saved by the server.
    expect(fetchMock.mock.calls.map(([url]) => url).filter((url) => !url.endsWith("/GetRefusals"))).toEqual([]);
    expect(clicked.map((c) => c.download)).toEqual(["cm.yaml"]);
  });
});
