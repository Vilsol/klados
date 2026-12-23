import {screen, waitFor} from "@testing-library/svelte";
import {expect, it, vi} from "vitest";
import {openPortForward} from "../port-forward";

vi.mock("$lib/components/PortForwardDialog.svelte", async () => ({default: (await import("./ForwardStub.svelte")).default}));

it("opens the app's dialog for the target and port, until it is closed", async () => {
  const opened = async (target: Parameters<typeof openPortForward>[1]["target"]) => {
    await openPortForward("k1", {target, port: 8080});
    const prefills = JSON.parse(screen.getByTestId("dialog").textContent);
    screen.getByRole("button", {name: "Cancel"}).click();
    await waitFor(() => expect(screen.queryByTestId("dialog")).toBeNull());
    return prefills;
  };
  const same = {prefillContext: "k1", prefillNamespace: "shop", prefillTarget: "web", prefillRemotePort: 8080};
  expect(await opened({gvr: "core.v1.services", namespace: "shop", name: "web"})).toEqual({...same, prefillTargetKind: "selector", prefillGVR: "core.v1.services"});
  expect(await opened({gvr: "core.v1.pods", namespace: "shop", name: "web"})).toEqual({...same, prefillTargetKind: "pod", prefillGVR: ""});
});
