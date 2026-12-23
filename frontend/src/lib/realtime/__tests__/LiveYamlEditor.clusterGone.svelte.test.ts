import {describe, it, expect, vi} from "vitest";
import {render, waitFor} from "@testing-library/svelte";

const {editorProps, notifyError} = vi.hoisted(() => ({editorProps: {current: null as Record<string, unknown> | null}, notifyError: vi.fn()}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  GetResourceRaw: vi.fn().mockResolvedValue({kind: "ConfigMap", metadata: {name: "cm", resourceVersion: "1"}}),
  UpdateResourceRaw: vi.fn(),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/schemaservice.js", () => ({GetSchema: vi.fn().mockResolvedValue({})}));
vi.mock("@klados/ui", () => ({
  YAMLEditor: vi.fn((_a: unknown, props: Record<string, unknown>) => {
    editorProps.current = props;
  }),
}));
vi.mock("@klados/ui/notification", () => ({notificationStore: {error: notifyError, success: vi.fn(), push: vi.fn()}}));

import {GetResourceRaw} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import {clusterStore} from "$lib/stores/cluster.svelte";
import LiveYamlEditor from "../components/detail/LiveYamlEditor.svelte";

const handed = () => editorProps.current;

const props = {obj: {metadata: {resourceVersion: "1"}}, ctxName: "kb", gvr: "core.v1.configmaps", namespace: "default", name: "cm"};

describe("LiveYamlEditor", () => {
  it("refuses saves on a context no longer listed, saying why", async () => {
    render(LiveYamlEditor, {props: {...props, clusterGone: true}});
    await waitFor(() => expect(handed()).not.toBeNull());
    expect(handed()?.saveDisabledReason).toBe("This cluster is no longer in your kubeconfig files: changes cannot be saved");
  });

  it("lets a listed context save", async () => {
    editorProps.current = null;
    render(LiveYamlEditor, {props});
    await waitFor(() => expect(handed()).not.toBeNull());
    expect(handed()?.saveDisabledReason).toBe("");
  });

  it("reads an object again that could not be read, when its cluster is back", async () => {
    editorProps.current = null;
    clusterStore.connectionStatus = {kb: "error"};
    vi.mocked(GetResourceRaw).mockRejectedValueOnce(new Error('cluster "prod" is unreachable'));
    const {findByText} = render(LiveYamlEditor, {props});
    await findByText(/is unreachable/);
    clusterStore.connectionStatus = {kb: "connected"};
    await waitFor(() => expect(handed()).not.toBeNull());
    clusterStore.connectionStatus = {};
  });

  // The server refuses a save on a read-only cluster; the editor hands on
  // the failed save's message (the transport already dropped connect's
  // "[code]" prefix) and it shows as a toast, as sent.
  it("shows the server's read-only refusal of a save", async () => {
    editorProps.current = null;
    render(LiveYamlEditor, {props});
    await waitFor(() => expect(handed()).not.toBeNull());
    (handed()?.onNotify as (msg: string, type: string) => void)('saving YAML refused: cluster "prod · b.yaml" is read-only', "error");
    expect(notifyError).toHaveBeenCalledWith('saving YAML refused: cluster "prod · b.yaml" is read-only');
  });
});
