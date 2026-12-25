import {cleanup, fireEvent, render, screen} from "@testing-library/svelte";
import {fromJsonString} from "@bufbuild/protobuf";
import {afterEach, beforeAll, describe, expect, it, vi} from "vitest";
import {ErrorCode, FilterTerm_Field, SubKind, ViewQuerySchema} from "../../../gen/klados/v1/realtime_pb";
import type {Post} from "../bulk";
import {RealtimeClient} from "../client";
import ViewList from "../components/ViewList.svelte";
import {FakeScheduler, FakeServer, type FakeSession, tick} from "./fake";
import {ScriptedView, rows} from "./scripted-view";
import {shortcutStore} from "$lib/stores/shortcuts.svelte";
import {fireShortcutAction} from "$lib/stores/shortcutActions";
import {focusedPVC} from "$lib/utils/focusedPVC";

vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetColumnPrefs: vi.fn().mockResolvedValue(null),
  GetCompactRows: vi.fn().mockResolvedValue(false),
  SetColumnPrefs: vi.fn(),
  DeleteColumnPrefs: vi.fn(),
  SetCompactRows: vi.fn(),
  SetSavedFilters: vi.fn(),
  SetClusterSavedFilters: vi.fn(),
  GetSavedFilters: vi.fn().mockResolvedValue([]),
  GetClusterPrefs: vi.fn().mockResolvedValue(null),
  GetResolvedPrefs: vi.fn().mockResolvedValue(null),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({DeleteResource: vi.fn()}));
const access = vi.hoisted(() => ({mutate: true, selected: [] as string[], refusals: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", async (original) => ({...(await original<object>()), GetRefusals: access.refusals}));
vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {connectionStatus: {}, canMutate: () => access.mutate, getSelectedNamespaces: () => access.selected, setNamespaces: vi.fn(), resolveOwnerGVR: () => undefined, activeContext: "kind", label: (id: string) => ({kfirst: "kind · home.yaml", kind: "kind · work.yaml"})[id] ?? "Unlisted cluster", contexts: [{id: "kfirst", name: "kind", displayName: "kind · home.yaml"}, {id: "kind", name: "kind", displayName: "kind · work.yaml"}]},
}));

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, "clientHeight", {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute("role") === "grid" ? 360 : 0;
    },
  });
});

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
  access.mutate = true;
  access.selected = [];
  access.refusals.mockReset();
  cleanup();
});

async function flush(scheduler: FakeScheduler) {
  for (let i = 0; i < 3; i++) {
    await tick();
    scheduler.runFrames();
  }
  await tick();
}

interface Sent {
  url: string;
  body: {context: string; gvr: string; targets: {uid: string; namespace: string; name: string}[]; force?: boolean};
}

async function mount(n: number, post?: Post, exporter?: (q: string, f: string) => Promise<void>, gvr = "core.v1.pods") {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome();
  await tick();
  const {container} = render(ViewList, {contextName: "kind", gvr, client, scheduler, searchDebounceMs: 0, bulkPost: post, exporter});
  await session.waitFor("openView");
  const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, rows(n));
  view.push();
  await flush(scheduler);
  view.push();
  await flush(scheduler);
  return {session, scheduler, view, container};
}

function answerKeys(session: FakeSession, keys: {uid: string; name: string}[]) {
  const req = session.of("resolveKeys").at(-1);
  session.send({
    case: "keysPage",
    value: {requestId: req?.requestId ?? 0, total: keys.length, last: true, keys: keys.map((k) => ({...k, namespace: "default"}))},
  });
}

describe("ViewList and the rights of the user", () => {
  const why = "The cluster does not let you delete pods in namespace default";

  it("asks about what is selected, and turns off what the cluster does not let the user do", async () => {
    access.refusals.mockResolvedValue({delete: why});
    const {scheduler, container} = await mount(3);
    expect(access.refusals).not.toHaveBeenCalled();
    await fireEvent.click(screen.getByRole("checkbox", {name: "Select pod-0000001"}));
    await flush(scheduler);
    expect(access.refusals).toHaveBeenLastCalledWith("kind", "core.v1.pods", [{namespace: "default", name: "pod-0000001"}], ["delete", "label", "annotate", "bulk-scale"], undefined);
    const button = (name: string) => [...container.querySelectorAll<HTMLButtonElement>("[data-bulk-bar] button")].find((b) => b.textContent?.trim() === name);
    expect([button("Delete")?.disabled, button("Delete")?.title, button("Labels")?.disabled]).toEqual([true, why, false]);
    fireShortcutAction("deleteSelected");
    await flush(scheduler);
    expect(document.querySelector("[data-bulk-dialog]")).toBeNull();
  });

  it("asks about the selected namespaces when all that match are selected", async () => {
    access.refusals.mockResolvedValue({});
    access.selected = ["a", "b"];
    const {scheduler, container} = await mount(3);
    const selectAll = container.querySelector<HTMLElement>("[data-select-all]");
    if (!selectAll) throw new Error("no select-all");
    await fireEvent.click(selectAll);
    await flush(scheduler);
    expect(access.refusals.mock.lastCall?.[2]).toEqual([{namespace: "a", name: ""}, {namespace: "b", name: ""}]);
  });

  it("asks when the menu of a row opens, and leaves its lines where they are", async () => {
    let answer: (r: Record<string, string>) => void = () => {};
    access.refusals.mockReturnValue(new Promise((r) => { answer = r; }));
    const {scheduler} = await mount(3);
    const row = screen.getByText("pod-0000002");
    await fireEvent.contextMenu(row);
    await flush(scheduler);
    const lines = () => screen.getAllByRole("menuitem").map((b) => [b.textContent?.trim(), (b as HTMLButtonElement).disabled]);
    const before = lines();
    expect(before).toContainEqual(["Delete", false]);
    answer({delete: why, exec: "no shell"});
    await flush(scheduler);
    expect(lines()).toEqual(before.map(([name, off]) => [name, off || name === "Delete" || name === "Open terminal"]));
  });
});

describe("ViewList bulk actions and export", () => {
  it("freezes 'all matching' at confirmation and sends UIDs, so an object replaced meanwhile is reported, not touched", async () => {
    const sent: Sent[] = [];
    const post: Post = async (url, body) => {
      const parsed = JSON.parse(body) as Sent["body"];
      sent.push({url, body: parsed});
      // What the server answers: the live object behind pod-0000001 now has another UID.
      const results = parsed.targets.map((t) => ({...t, status: t.uid === "uid-0000001" ? "replaced" : "ok"}));
      return new Response(JSON.stringify({results}), {status: 200});
    };
    const {session, scheduler, view, container} = await mount(3, post);
    const selectAll = container.querySelector<HTMLElement>("[data-select-all]");
    if (!selectAll) throw new Error("no select-all");
    await fireEvent.click(selectAll);
    expect(container.querySelector("[data-bulk-bar]")?.textContent).toContain("All 3 matching rows selected");

    await fireEvent.click(screen.getByRole("button", {name: "Delete"}));
    await session.waitFor("resolveKeys");
    expect(session.of("resolveKeys")[0]).toMatchObject({offset: 0, limit: 0, queryRev: 1});
    answerKeys(session, [
      {uid: "uid-0000000", name: "pod-0000000"},
      {uid: "uid-0000001", name: "pod-0000001"},
      {uid: "uid-0000002", name: "pod-0000002"},
    ]);
    await flush(scheduler);
    expect(document.querySelector("[data-bulk-count]")?.textContent).toContain("3 objects");

    // pod-0000001 is deleted and recreated under the same name before the user confirms.
    view.rows = view.rows.map((r) => (r.uid === "uid-0000001" ? {...r, uid: "uid-recreated"} : r));
    view.push();
    await flush(scheduler);

    const confirm = document.querySelector<HTMLButtonElement>("[data-bulk-dialog=delete] button.bg-destructive");
    if (!confirm) throw new Error("no confirm button");
    await fireEvent.click(confirm);
    await flush(scheduler);

    expect(sent).toHaveLength(1);
    expect(sent[0]?.url).toMatch(/\/bulk\/delete$/);
    expect(sent[0]?.body.targets.map((t) => t.uid)).toEqual(["uid-0000000", "uid-0000001", "uid-0000002"]);
    expect(document.querySelector("[data-bulk-problem=replaced]")?.textContent).toContain("pod-0000001");
    expect(document.querySelector("[data-bulk-progress]")?.textContent).toContain("2 done");
    expect(container.querySelector("[data-bulk-bar]")).toBeNull();
  });

  it("Ctrl+Enter runs the open delete dialog once, with force when checked, and not before it opens", async () => {
    const sent: Sent[] = [];
    const post: Post = async (url, body) => {
      const parsed = JSON.parse(body) as Sent["body"];
      sent.push({url, body: parsed});
      return new Response(JSON.stringify({results: parsed.targets.map((t) => ({...t, status: "ok"}))}), {status: 200});
    };
    const {scheduler, container} = await mount(3, post);
    await toggleRow(container, "pod-0000001");
    fireShortcutAction("confirmDialog");
    await flush(scheduler);
    expect(sent).toEqual([]);

    await fireEvent.click(screen.getByRole("button", {name: "Delete"}));
    await flush(scheduler);
    await fireEvent.click(screen.getByRole("checkbox", {name: "Force (grace period 0)"}));
    fireShortcutAction("confirmDialog");
    fireShortcutAction("confirmDialog");
    await flush(scheduler);

    expect(sent).toHaveLength(1);
    expect(sent[0]?.url).toMatch(/\/bulk\/delete$/);
    expect(sent[0]?.body).toMatchObject({force: true, targets: [expect.objectContaining({uid: "uid-0000001"})]});
  });

  it("refuses to freeze a selection above the server's key limit", async () => {
    const {session, scheduler, container} = await mount(3);
    const selectAll = container.querySelector<HTMLElement>("[data-select-all]");
    if (!selectAll) throw new Error("no select-all");
    await fireEvent.click(selectAll);
    await fireEvent.click(screen.getByRole("button", {name: "Labels"}));
    await session.waitFor("resolveKeys");
    const req = session.of("resolveKeys")[0];
    session.send({case: "subError", value: {kind: SubKind.REQUEST, id: req?.requestId ?? 0, code: ErrorCode.RESOURCE_EXHAUSTED, message: "too many"}});
    await flush(scheduler);
    expect(document.querySelector("[data-bulk-count]")?.textContent).toContain("narrow the filter");
  });

  it("applies a saved filter as server-side filter terms", async () => {
    const {preferencesStore} = await import("$lib/stores/preferences.svelte");
    preferencesStore.prefs = {...preferencesStore.prefs, savedFilters: {"core.v1.pods": [{name: "frontend", labels: {app: "web"}, search: "api"}]}};
    const {session, scheduler} = await mount(3);
    await fireEvent.click(screen.getByTitle("Saved filters"));
    await fireEvent.click(screen.getByText("frontend"));
    await flush(scheduler);
    await session.waitFor("updateView");
    const terms = session.of("updateView").at(-1)?.query?.filter?.terms;
    expect(terms).toEqual(
      expect.arrayContaining([
        expect.objectContaining({field: FilterTerm_Field.LABEL, value: "app=web"}),
        expect.objectContaining({field: FilterTerm_Field.NAME, value: "api"}),
      ]),
    );
    preferencesStore.prefs = {...preferencesStore.prefs, savedFilters: undefined};
  });

  it("exports the filtered view's whole query", async () => {
    const exporter = vi.fn().mockResolvedValue(undefined);
    const {session, scheduler, container} = await mount(3, undefined, exporter);
    const input = container.querySelector<HTMLInputElement>("input");
    if (!input) throw new Error("no search input");
    input.value = "web ";
    await fireEvent.input(input);
    await flush(scheduler);
    await session.waitFor("updateView");
    await fireEvent.click(screen.getByRole("button", {name: "Export"}));
    await fireEvent.click(screen.getByRole("menuitem", {name: "YAML"}));
    expect(exporter).toHaveBeenCalledTimes(1);
    const [json, format] = exporter.mock.calls[0] as [string, string];
    expect(format).toBe("yaml");
    const q = fromJsonString(ViewQuerySchema, json);
    expect(q).toMatchObject({context: "kind", gvr: "core.v1.pods"});
    expect(q.filter?.terms).toEqual([expect.objectContaining({field: FilterTerm_Field.NAME, value: "web"})]);
  });
});

function press(init: KeyboardEventInit) {
  shortcutStore.dispatch(new KeyboardEvent("keydown", {bubbles: true, cancelable: true, ...init}));
}

function toggleRow(container: HTMLElement, name: string) {
  const box = [...container.querySelectorAll<HTMLElement>("[role=checkbox]")].find((b) => [`Select ${name}`, `Deselect ${name}`].includes(b.getAttribute("aria-label") ?? ""));
  if (!box) throw new Error(`no checkbox for ${name}`);
  return fireEvent.click(box);
}

describe("the Delete key on the list", () => {
  it("opens the bulk delete dialog for the selection", async () => {
    const {scheduler, container} = await mount(3);
    await toggleRow(container, "pod-0000001");
    press({key: "Delete"});
    await flush(scheduler);
    const dialog = document.querySelector("[data-bulk-dialog=delete]");
    expect(dialog).not.toBeNull();
    expect(dialog?.querySelector("[data-bulk-count]")?.textContent).toContain("1 object");
  });

  it("says beforehand which of the objects will be refused", async () => {
    const some = "The cluster does not let you delete pods in namespace default: 1 of these 2 objects will be refused";
    access.refusals.mockImplementation(async (_ctx, _gvr, _objects, _actions, of) => (of ? {delete: some} : {}));
    const {scheduler, container} = await mount(3);
    await toggleRow(container, "pod-0000001");
    await toggleRow(container, "pod-0000002");
    press({key: "Delete"});
    await flush(scheduler);
    expect(access.refusals).toHaveBeenLastCalledWith("kind", "core.v1.pods", [{namespace: "default", name: "pod-0000001"}, {namespace: "default", name: "pod-0000002"}], ["delete"], true);
    expect(document.querySelector("[data-bulk-refused]")?.textContent).toBe(`${some}.`);
  });

  it("does nothing with nothing selected", async () => {
    const {scheduler} = await mount(3);
    press({key: "Delete"});
    await flush(scheduler);
    expect(document.querySelector("[data-bulk-dialog]")).toBeNull();
  });

  it("does nothing in read-only mode, even with rows selected", async () => {
    access.mutate = false;
    const {scheduler, container} = await mount(3);
    press({key: "a", ctrlKey: true});
    await flush(scheduler);
    expect(container.querySelector("[data-bulk-bar]")?.textContent).toContain("All 3 matching rows selected");
    press({key: "Delete"});
    await flush(scheduler);
    expect(document.querySelector("[data-bulk-dialog]")).toBeNull();
  });
});

describe("Browse volume on the new list", () => {
  const PVC = "core.v1.persistentvolumeclaims";

  it("finds the one selected PVC, and nothing for none, two or after the list closes", async () => {
    const {container} = await mount(3, undefined, undefined, PVC);
    expect(focusedPVC()).toBeNull();
    await toggleRow(container, "pod-0000002");
    expect(focusedPVC()).toEqual({contextName: "kind", namespace: "default", name: "pod-0000002"});
    await toggleRow(container, "pod-0000000");
    expect(focusedPVC()).toBeNull();
    await toggleRow(container, "pod-0000000");
    expect(focusedPVC()).toEqual({contextName: "kind", namespace: "default", name: "pod-0000002"});
    cleanup();
    expect(focusedPVC()).toBeNull();
  });

  it("ignores a selection on a list of another kind", async () => {
    const {container} = await mount(3);
    await toggleRow(container, "pod-0000002");
    expect(focusedPVC()).toBeNull();
  });
});

describe("stronger delete confirmations", () => {
  it("asks for the count to be typed before a bulk delete above the threshold", async () => {
    const sent: string[] = [];
    const post: Post = async (url, body) => {
      sent.push(url);
      const parsed = JSON.parse(body) as Sent["body"];
      return new Response(JSON.stringify({results: parsed.targets.map((t) => ({...t, status: "ok"}))}), {status: 200});
    };
    const {session, scheduler, container} = await mount(12, post);
    const selectAll = container.querySelector<HTMLElement>("[data-select-all]");
    if (!selectAll) {
      throw new Error("no select-all");
    }
    await fireEvent.click(selectAll);
    await fireEvent.click(screen.getByRole("button", {name: "Delete"}));
    await session.waitFor("resolveKeys");
    answerKeys(session, rows(12).map((r) => ({uid: r.uid, name: r.name})));
    await flush(scheduler);

    const confirm = document.querySelector<HTMLButtonElement>("[data-bulk-dialog=delete] button.bg-destructive");
    if (!confirm) {
      throw new Error("no confirm button");
    }
    expect(confirm.disabled).toBe(true);
    const dialogText = document.querySelector("[data-bulk-dialog=delete]")?.textContent ?? "";
    expect(dialogText).toContain("in cluster kind · work.yaml");
    expect(dialogText).toContain("Delete resources in kind · work.yaml");
    const typed = screen.getByLabelText("Type 12 to confirm");
    await fireEvent.input(typed, {target: {value: "11"}});
    expect(confirm.disabled).toBe(true);
    await fireEvent.input(typed, {target: {value: "12"}});
    expect(confirm.disabled).toBe(false);
    await fireEvent.click(confirm);
    await flush(scheduler);
    expect(sent).toHaveLength(1);
  });

  it("scales to no empty number", async () => {
    const {scheduler, container} = await mount(3, undefined, undefined, "apps.v1.deployments");
    await toggleRow(container, "pod-0000000");
    await fireEvent.click(screen.getByRole("button", {name: "Scale"}));
    await flush(scheduler);
    const confirm = [...document.querySelectorAll<HTMLButtonElement>("[data-bulk-dialog=scale] button")].find((b) => b.textContent?.trim() === "Scale");
    expect(confirm?.disabled).toBe(false);
    await fireEvent.input(screen.getByLabelText("Replicas"), {target: {value: ""}});
    expect(confirm?.disabled).toBe(true);
  });

  it("asks for a namespace's name to be typed before deleting its row", async () => {
    const {DeleteResource} = await import("$api/github.com/Vilsol/klados/internal/services/resourceservice.js");
    vi.mocked(DeleteResource).mockResolvedValue(undefined);
    const {scheduler} = await mount(2, undefined, undefined, "core.v1.namespaces");
    await fireEvent.click(screen.getByRole("button", {name: "Delete pod-0000001"}));
    await flush(scheduler);

    const dialog = await screen.findByRole("dialog");
    expect(dialog.textContent).toContain("everything in it");
    const confirm = Array.from(dialog.querySelectorAll("button")).find((b) => b.textContent?.trim() === "Delete");
    if (!confirm) {
      throw new Error("no Delete button in the dialog");
    }
    expect(confirm.disabled).toBe(true);
    await fireEvent.input(screen.getByLabelText("Type pod-0000001 to confirm"), {target: {value: "pod-0000001"}});
    await fireEvent.click(confirm);
    expect(DeleteResource).toHaveBeenCalledWith("kind", "core.v1.namespaces", "default", "pod-0000001");
  });
});
