import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, screen, fireEvent, waitFor, cleanup} from "@testing-library/svelte";
import {create, toBinary} from "@bufbuild/protobuf";
import {base64Encode} from "@bufbuild/protobuf/wire";
import {VolumeBrowserCollisionSchema} from "../../gen/klados/v1/volumebrowser_pb";
import {EmptyResponseSchema, JsonResponseSchema} from "../../gen/klados/v1/resource_pb";
import {volumeBrowserStore} from "$lib/stores/volumeBrowser.svelte";
import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";
import Harness from "./VolumeBrowserCollisionHarness.svelte";

const encoder = new TextEncoder();
const fetchMock = vi.fn();

// The wire form connect-go writes for a unary error: JSON, with each detail's
// protobuf bytes base64-encoded.
function collisionResponse(): Response {
  const detail = toBinary(
    VolumeBrowserCollisionSchema,
    create(VolumeBrowserCollisionSchema, {existingPodName: "pvc-browser-old", existingId: "old-id"}),
  );
  const body = {
    code: "already_exists",
    message: 'volume browser already attached: pod "pvc-browser-old" (id old-id)',
    details: [{type: "klados.v1.VolumeBrowserCollision", value: base64Encode(detail, "std_raw")}],
  };
  return new Response(JSON.stringify(body), {status: 409, headers: {"Content-Type": "application/json"}});
}

function protoResponse(bytes: Uint8Array<ArrayBuffer>): Response {
  return new Response(bytes, {status: 200, headers: {"Content-Type": "application/proto"}});
}

function method(url: unknown): string {
  return new URL(String(url)).pathname.split("/").pop() ?? "";
}

function calls(name: string): unknown[][] {
  return fetchMock.mock.calls.filter((c) => method(c[0]) === name);
}

beforeEach(() => {
  vi.stubGlobal("fetch", fetchMock);
  fetchMock.mockReset();
  fetchMock.mockImplementation(async (url: string) => {
    switch (method(url)) {
      case "Spawn":
        return collisionResponse();
      case "Replace":
        return protoResponse(
          toBinary(
            JsonResponseSchema,
            create(JsonResponseSchema, {
              resultJson: encoder.encode(JSON.stringify({id: "new-id", namespace: "ns1", podName: "pvc-browser-new"})),
            }),
          ),
        );
      default:
        return protoResponse(toBinary(EmptyResponseSchema, create(EmptyResponseSchema)));
    }
  });
  bottomPanelStore.tabs = [];
  notificationStore.notifications = [];
  volumeBrowserStore.collision = null;
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  bottomPanelStore.tabs = [];
});

describe("volume browser collision over the Connect transport", () => {
  it("names the existing pod in the dialog", async () => {
    render(Harness);
    const done = volumeBrowserStore.spawn("ctx", "ns1", "data-pvc");

    expect(await screen.findByText("pvc-browser-old")).toBeTruthy();
    expect(screen.getByText("data-pvc")).toBeTruthy();
    await fireEvent.click(screen.getByText("Cancel"));
    await done;
    expect(bottomPanelStore.tabs).toHaveLength(0);
    expect(notificationStore.notifications).toEqual([]);
  });

  it("attaches to the existing pod", async () => {
    render(Harness);
    const done = volumeBrowserStore.spawn("ctx", "ns1", "data-pvc");

    await fireEvent.click(await screen.findByText("Attach"));
    await done;

    expect(screen.queryByText("Attach")).toBeNull();
    expect(notificationStore.notifications).toEqual([]);
    expect(calls("Replace")).toHaveLength(0);
    expect(bottomPanelStore.tabs).toHaveLength(1);
    expect(bottomPanelStore.tabs[0]).toMatchObject({kind: "terminal-pending", name: "pvc-browser-old", managedId: "old-id"});
    expect(calls("AttachTab")).toHaveLength(1);
  });

  it("replaces the existing pod", async () => {
    render(Harness);
    const done = volumeBrowserStore.spawn("ctx", "ns1", "data-pvc");

    await fireEvent.click(await screen.findByText("Replace"));
    await done;

    expect(calls("Replace")).toHaveLength(1);
    await waitFor(() => expect(bottomPanelStore.tabs).toHaveLength(1));
    expect(bottomPanelStore.tabs[0]).toMatchObject({name: "pvc-browser-new", managedId: "new-id"});
  });
});
