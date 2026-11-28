import {describe, it, expect, beforeEach, afterEach, vi} from "vitest";
import {render, screen, fireEvent, waitFor, cleanup} from "@testing-library/svelte";
import {Events} from "@wailsio/runtime";
import {EditorView} from "@codemirror/view";

const rpc = vi.hoisted(() => ({
  ListResourcesWithVersion: vi.fn(),
  GetResource: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  ListResourcesWithVersion: rpc.ListResourcesWithVersion,
  GetResource: rpc.GetResource,
  StartWatch: vi.fn().mockResolvedValue(undefined),
  StopWatch: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/metricsservice.js", () => ({
  GetListMetrics: vi.fn().mockResolvedValue({}),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetColumnPrefs: vi.fn().mockResolvedValue(null),
  GetCompactRows: vi.fn().mockResolvedValue(false),
  SetColumnPrefs: vi.fn().mockResolvedValue(undefined),
  DeleteColumnPrefs: vi.fn().mockResolvedValue(undefined),
  SetCompactRows: vi.fn().mockResolvedValue(undefined),
  GetConfig: vi.fn().mockResolvedValue({}),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice.js", () => ({
  Activate: vi.fn().mockResolvedValue(undefined),
  Deactivate: vi.fn().mockResolvedValue(undefined),
  ListNamespaces: vi.fn().mockResolvedValue([]),
  GetActiveNamespace: vi.fn().mockResolvedValue(""),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({
  SetLastActiveContext: vi.fn().mockResolvedValue(undefined),
  SetReadOnly: vi.fn().mockResolvedValue(undefined),
  GetCapabilities: vi.fn().mockResolvedValue({}),
  LogFrontend: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("$lib/components/ResourceList.svelte", async () => ({default: (await import("./stubs/ResourceListStub.svelte")).default}));
vi.mock("$lib/components/ResourceDetail.svelte", async () => ({default: (await import("./stubs/ResourceDetailStub.svelte")).default}));

import ResourceListPage from "../../routes/ResourceListPage.svelte";
import {setRegistryLoaded} from "$lib/registry/loaded.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";

type Handler = (e: {data: unknown}) => void;
const handlers = new Map<string, Handler>();

const DEPLOY_GVR = "apps.v1.deployments";
const deployment = {kind: "Deployment", metadata: {name: "web", namespace: "default", uid: "deploy-uid", resourceVersion: "1"}};
const service = {kind: "Service", metadata: {name: "web", namespace: "default", uid: "svc-uid", resourceVersion: "7"}};

function emit(type: string, object: unknown) {
  handlers.get(`watch:ctx:${DEPLOY_GVR}:`)?.({data: {type, object}});
}

async function renderPage() {
  render(ResourceListPage, {props: {params: {ctx: "ctx", gvr: DEPLOY_GVR}}});
  await screen.findByText("select Deployment/web");
}

describe("ResourceListPage detail drawer", () => {
  beforeEach(() => {
    setRegistryLoaded();
    handlers.clear();
    vi.mocked(Events.On).mockImplementation(((name: string, cb: Handler) => {
      handlers.set(name, cb);
      return vi.fn();
    }) as unknown as typeof Events.On);
    rpc.ListResourcesWithVersion.mockResolvedValue({items: [deployment], resourceVersion: "1"});
    rpc.GetResource.mockResolvedValue(service);
  });

  afterEach(() => {
    cleanup();
    vi.mocked(Events.On).mockReset();
    vi.mocked(Events.On).mockReturnValue(vi.fn());
    clusterStore.activeContext = null;
  });

  it("keeps a drawer of another kind when a same-named object in the list updates", async () => {
    await renderPage();

    await fireEvent.click(screen.getByText("select Deployment/web"));
    await fireEvent.click(screen.getByText("open service"));
    await waitFor(() => expect(screen.getByTestId("detail").textContent).toBe("core.v1.services|Service/web@7|live"));

    emit("MODIFIED", {...deployment, metadata: {...deployment.metadata, resourceVersion: "2"}});
    await new Promise((r) => setTimeout(r, 0));

    expect(screen.getByTestId("detail").textContent).toBe("core.v1.services|Service/web@7|live");
  });

  it("follows live updates of the selected object by uid", async () => {
    await renderPage();
    await fireEvent.click(screen.getByText("select Deployment/web"));

    await waitFor(() => expect(screen.getByTestId("detail").textContent).toBe(`${DEPLOY_GVR}|Deployment/web@1|live`));

    emit("MODIFIED", {...deployment, metadata: {...deployment.metadata, resourceVersion: "2"}});

    await waitFor(() => expect(screen.getByTestId("detail").textContent).toBe(`${DEPLOY_GVR}|Deployment/web@2|live`));
  });

  it("does not swap to a recreated object with the same name", async () => {
    await renderPage();
    await fireEvent.click(screen.getByText("select Deployment/web"));

    emit("DELETED", deployment);
    emit("ADDED", {kind: "Deployment", metadata: {name: "web", namespace: "default", uid: "new-uid", resourceVersion: "9"}});

    await waitFor(() => expect(screen.getByTestId("detail").textContent).toBe(`${DEPLOY_GVR}|Deployment/web@1|deleted`));
  });

  it("marks the drawer deleted when the selected object is removed", async () => {
    await renderPage();
    await fireEvent.click(screen.getByText("select Deployment/web"));

    emit("DELETED", deployment);

    await waitFor(() => expect(screen.getByTestId("detail").textContent).toBe(`${DEPLOY_GVR}|Deployment/web@1|deleted`));
  });

  it("asks before switching rows discards unsaved YAML edits in the drawer", async () => {
    const other = {kind: "Deployment", metadata: {name: "api", namespace: "default", uid: "api-uid", resourceVersion: "3"}};
    rpc.ListResourcesWithVersion.mockResolvedValue({items: [deployment, other], resourceVersion: "1"});
    const confirmSpy = vi.fn().mockReturnValue(false);
    window.confirm = confirmSpy as unknown as typeof window.confirm;
    await renderPage();
    await fireEvent.click(screen.getByText("select Deployment/web"));

    await fireEvent.click(await screen.findByText("Edit"));
    const view = EditorView.findFromDOM(document.querySelector(".cm-editor") as HTMLElement);
    if (!view) {
      throw new Error("no editor");
    }
    view.dispatch({changes: {from: view.state.doc.length, insert: "# unsaved\n"}});

    await fireEvent.click(screen.getByText("select Deployment/api"));

    expect(confirmSpy).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("detail").textContent).toBe(`${DEPLOY_GVR}|Deployment/web@1|live`);
    expect(view.state.doc.toString()).toContain("# unsaved");
  });
});
