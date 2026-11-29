import {describe, it, expect, beforeEach, afterEach, vi} from "vitest";
import {render, screen, fireEvent, waitFor, cleanup} from "@testing-library/svelte";
import {paths} from "$lib/paths";

const rpc = vi.hoisted(() => ({GetResource: vi.fn()}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  ListAPIResources: vi.fn().mockResolvedValue([]),
  GetResource: rpc.GetResource,
  StartWatch: vi.fn().mockResolvedValue(undefined),
  StopWatch: vi.fn().mockResolvedValue(undefined),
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

vi.mock("$api/github.com/Vilsol/klados/internal/services/portforwardservice.js", () => ({
  ListForwards: vi.fn().mockResolvedValue([]),
  StopForward: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({
  GetPluginSidebarEntries: vi.fn().mockResolvedValue([]),
}));

import Sidebar from "$lib/components/Sidebar.svelte";
import CRDTreeNode from "$lib/components/CRDTreeNode.svelte";
import BindingPanel from "$lib/components/panels/BindingPanel.svelte";
import ResourceDetailPage from "../../routes/ResourceDetailPage.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {sessionStore} from "$lib/stores/session.svelte";

const ARN = "arn:aws:eks:us-east-1:123456789012:cluster/prod";

describe("navigation encodes route parameters", () => {
  beforeEach(() => {
    sessionStore.sidebarCollapsed = false;
    rpc.GetResource.mockReset();
    rpc.GetResource.mockResolvedValue({metadata: {name: "admin"}});
  });

  afterEach(() => {
    cleanup();
    clusterStore.activeContext = null;
    window.location.hash = "";
  });

  it("sidebar entries navigate to the encoded list path and highlight it", async () => {
    clusterStore.activeContext = ARN;
    render(Sidebar);

    await fireEvent.click(screen.getByText("Pods"));

    await waitFor(() => expect(window.location.hash).toBe(`#${paths.list(ARN, "core.v1.pods")}`));
    await waitFor(() => expect(screen.getByText("Pods").closest("button")?.className).toContain("text-accent"));
  });

  it("sidebar overview and events navigate to encoded paths", async () => {
    clusterStore.activeContext = ARN;
    render(Sidebar);

    await fireEvent.click(screen.getByText("Overview"));
    await waitFor(() => expect(window.location.hash).toBe(`#${paths.cluster(ARN)}`));

    await fireEvent.click(screen.getByText("Event Stream"));
    await waitFor(() => expect(window.location.hash).toBe(`#${paths.events(ARN)}`));
  });

  it("CRD tree links use the encoded list path", () => {
    const gvr = "cert-manager.io.v1.certificates";
    render(CRDTreeNode, {
      props: {
        node: {label: "io", fullSuffix: "io", children: [], directGvrs: [{gvr, kind: "Certificate"}]},
        expanded: new Set(["io"]),
        onToggle: vi.fn(),
        ctxName: ARN,
        activePath: paths.list(ARN, gvr),
      },
    });

    const link = screen.getByText("Certificate").closest("a");
    expect(link?.getAttribute("href")).toBe(`#${paths.list(ARN, gvr)}`);
    expect(link?.className).toContain("text-accent");
  });

  it("ClusterRole references open a cluster-scoped detail path", async () => {
    render(BindingPanel, {
      props: {
        ctxName: ARN,
        obj: {metadata: {name: "b", namespace: "ns"}, roleRef: {kind: "ClusterRole", name: "admin"}, subjects: []},
      },
    });

    await fireEvent.click(screen.getByText("admin"));

    await waitFor(() =>
      expect(window.location.hash).toBe(`#${paths.detail(ARN, "rbac.authorization.k8s.io.v1.clusterroles", "", "admin")}`),
    );
  });

  it("the detail page fetches cluster-scoped objects with an empty namespace", async () => {
    render(ResourceDetailPage, {
      props: {params: {ctx: ARN, gvr: "rbac.authorization.k8s.io.v1.clusterroles", ns: "_", name: "admin"}},
    });

    await waitFor(() => expect(rpc.GetResource).toHaveBeenCalled());
    expect(rpc.GetResource).toHaveBeenCalledWith(ARN, "rbac.authorization.k8s.io.v1.clusterroles", "", "admin");
  });
});
