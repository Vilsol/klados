// One tab of the bottom panel breaks: the unsaved YAML and the shell beside it live on, and
// so does the text of a YAML that breaks itself.
import {EditorView} from "@codemirror/view";
import {cleanup, fireEvent, render, screen, waitFor, within} from "@testing-library/svelte";
import {tick} from "svelte";
import {afterEach, beforeEach, expect, it, vi} from "vitest";

const GetResourceRaw = vi.hoisted(() => vi.fn());
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({GetResource: vi.fn(), GetResourceRaw, UpdateResourceRaw: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({GetCapabilities: vi.fn().mockResolvedValue({}), LogFrontend: vi.fn().mockResolvedValue(undefined)}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/windowservice.js", () => ({OpenPanelWindow: vi.fn(), ClosePanelWindow: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/volumebrowserservice.js", () => ({Stop: vi.fn().mockResolvedValue(undefined)}));
vi.mock("$lib/components/panels/LogsPanel.svelte", async () => ({default: (await import("./stubs/Breaks.svelte")).default}));
vi.mock("$lib/components/panels/TerminalPanel.svelte", async () => ({default: (await import("./stubs/TerminalPanelStub.svelte")).default}));
vi.mock("$lib/components/panels/AggregateLogsPanel.svelte", () => ({default: vi.fn()}));

import BottomPanel from "$lib/components/BottomPanel.svelte";
import {bottomPanelStore, type PanelKind} from "$lib/stores/bottom-panel.svelte";
import {on} from "./stubs/Breaks.svelte";
import {terminalLifecycle} from "./stubs/TerminalPanelStub.svelte";

const pod = (version: string) => ({apiVersion: "v1", kind: "Pod", metadata: {name: "web-1", namespace: "shop", uid: "u", resourceVersion: version}, spec: {}});
const add = (kind: PanelKind) =>
  bottomPanelStore.addTab({kind, resourceKind: "Pod", resourceName: "web-1", ctxName: "c", gvr: "core.v1.pods", namespace: "shop", name: "web-1", obj: pod("1")});
const tab = (id: string) => document.querySelector<HTMLElement>(`[data-panel-tab="${id}"]`) as HTMLElement;
const editor = (id: string) => EditorView.findFromDOM(tab(id).querySelector(".cm-editor") as HTMLElement) as EditorView;
const settle = async () => {
  await tick();
  await new Promise((r) => setTimeout(r));
};

let ids: Record<"yaml" | "terminal" | "logs", string>;
beforeEach(async () => {
  vi.stubGlobal("failsOnPurpose", true);
  Object.assign(on, {way: "", made: 0});
  terminalLifecycle.length = 0;
  bottomPanelStore.tabs = [];
  GetResourceRaw.mockReset().mockImplementation(async () => pod("1"));
  render(BottomPanel);
  ids = {terminal: add("terminal"), logs: add("logs"), yaml: add("yaml")};
  await waitFor(() => expect(tab(ids.yaml).querySelector(".cm-editor")).toBeTruthy());
  await fireEvent.click(within(tab(ids.yaml)).getByText("Edit"));
  editor(ids.yaml).dispatch({changes: {from: 0, insert: "# mine\n"}});
});
afterEach(() => {
  on.way = "";
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

it("a tab that breaks leaves the YAML and the shell beside it as they are", async () => {
  on.way = "render";
  const broken = add("logs");
  await settle();
  expect(within(tab(broken)).getByText("Klados failed to show the logs")).toBeTruthy();
  expect(within(tab(ids.logs)).getByTestId("breaks")).toBeTruthy();
  expect(editor(ids.yaml).state.doc.toString()).toMatch(/^# mine\n/);
  expect(terminalLifecycle).toEqual(["mount"]);
  // It can be closed, and nobody is asked.
  const ask = vi.spyOn(window, "confirm");
  await fireEvent.click(screen.getAllByLabelText("Close tab")[3]);
  expect(ask).not.toHaveBeenCalled();
  expect(tab(broken)).toBeNull();
});

it("a YAML that breaks has what was typed in it when it is opened again", async () => {
  GetResourceRaw.mockImplementation(async () => ({...pod("2"), toJSON: () => { throw new TypeError("on purpose"); }}));
  bottomPanelStore.setObj(ids.yaml, pod("2"));
  const panel = () => within(tab(ids.yaml));
  await waitFor(() => expect(panel().getByText("Klados failed to show the YAML")).toBeTruthy());
  expect(terminalLifecycle).toEqual(["mount"]);

  const ask = vi.spyOn(window, "confirm").mockReturnValue(false);
  await fireEvent.click(screen.getAllByLabelText("Close tab")[2]);
  expect(ask).toHaveBeenCalledOnce();

  GetResourceRaw.mockImplementation(async () => pod("2"));
  await fireEvent.click(panel().getByText("Open it again"));
  await waitFor(() => expect(tab(ids.yaml).querySelector(".cm-editor")).toBeTruthy());
  expect(editor(ids.yaml).state.doc.toString()).toMatch(/^# mine\n[^]*resourceVersion: "1"/);
  expect(editor(ids.yaml).state.readOnly).toBe(false);
  expect(panel().getByText("Save")).toBeTruthy();
});
