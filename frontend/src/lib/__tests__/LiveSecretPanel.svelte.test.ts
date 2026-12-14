import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, fireEvent, waitFor} from "@testing-library/svelte";

const {copyText, getResource, notify} = vi.hoisted(() => ({
  copyText: vi.fn(),
  getResource: vi.fn(),
  notify: {error: vi.fn(), success: vi.fn(), push: vi.fn()},
}));

vi.mock("@klados/ui", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@klados/ui")>()),
  copyText,
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  GetResource: getResource,
}));

vi.mock("$lib/realtime/live-detail", () => ({
  liveDetail: () => ({where: () => ({context: "ctx", gvr: "core.v1.secrets"})}),
}));

vi.mock("$lib/stores/notification.svelte", () => ({notificationStore: notify}));

import LiveSecretPanel from "$lib/realtime/components/detail/LiveSecretPanel.svelte";

const BINARY_5 = /binary, 5 bytes/;
const KEY_COUNT = /3 keys/;
const BASE64 = /base64/;
const b64 = (bytes: Uint8Array) => btoa(String.fromCharCode(...bytes));
const text = "héllo ✓ 日本 🚀";
const textB64 = b64(new TextEncoder().encode(text));
const binB64 = b64(new Uint8Array([0xff, 0xfe, 0x00, 0x41, 0xc3]));

const data = {text: textB64, bin: binB64, empty: ""};
const secret = {metadata: {name: "s", namespace: "ns", uid: "u1", resourceVersion: "1"}, type: "Opaque", data};
// The watched object the live panel gets has its values blanked.
const watched = {...secret, data: {text: "", bin: "", empty: ""}};

const component = LiveSecretPanel;
const obj = watched;

describe("LiveSecretPanel", () => {
  beforeEach(() => {
    getResource.mockReset();
    getResource.mockResolvedValue(secret);
  });

  it("shows the type and the key names, with the values hidden", () => {
    render(component, {props: {obj: {...watched, type: "kubernetes.io/tls"}}});
    expect(screen.getByText("kubernetes.io/tls")).toBeTruthy();
    expect(screen.getByText("text")).toBeTruthy();
    expect(screen.getByText("bin")).toBeTruthy();
    expect(screen.getByText(KEY_COUNT)).toBeTruthy();
    expect(screen.getAllByText("••••••••")).toHaveLength(3);
    expect(getResource).not.toHaveBeenCalled();
  });

  it("reads the values on reveal and hides them again", async () => {
    render(component, {props: {obj}});
    await fireEvent.click(screen.getByRole("button", {name: "Reveal value for text"}));
    expect(await screen.findByText(text)).toBeTruthy();
    expect(getResource).toHaveBeenCalledWith("ctx", "core.v1.secrets", "ns", "s");

    await fireEvent.click(screen.getByRole("button", {name: "Hide value for text"}));
    expect(screen.queryByText(text)).toBeNull();
  });

  it("says when there is no data", () => {
    render(component, {props: {obj: {metadata: {}, type: "Opaque", data: {}}}});
    expect(screen.getByText("No data")).toBeTruthy();
  });
});

describe("LiveSecretPanel values", () => {
  beforeEach(() => {
    copyText.mockReset();
    copyText.mockResolvedValue(undefined);
    getResource.mockReset();
    getResource.mockResolvedValue(secret);
    notify.error.mockReset();
    notify.success.mockReset();
  });

  async function reveal(key: string) {
    await fireEvent.click(screen.getByRole("button", {name: `Reveal value for ${key}`}));
  }

  it("shows multi-byte UTF-8 text as text", async () => {
    render(component, {props: {obj}});
    await reveal("text");
    expect(await screen.findByText(text)).toBeTruthy();
  });

  it("copies multi-byte UTF-8 text exactly", async () => {
    render(component, {props: {obj}});
    await fireEvent.click(screen.getByRole("button", {name: "Copy decoded value for text"}));
    await waitFor(() => expect(copyText).toHaveBeenCalledWith(text));
  });

  it("shows a value that is not UTF-8 as binary with a hex preview", async () => {
    render(component, {props: {obj}});
    await reveal("bin");
    expect(await screen.findByText(BINARY_5)).toBeTruthy();
    expect(screen.getByText("ff fe 00 41 c3")).toBeTruthy();
  });

  it("copies a binary value as its base64, byte-exact", async () => {
    render(component, {props: {obj}});
    await fireEvent.click(screen.getByRole("button", {name: "Copy decoded value for bin"}));
    await waitFor(() => expect(copyText).toHaveBeenCalledWith(binB64));
    await waitFor(() => expect(notify.success).toHaveBeenCalledWith(expect.stringMatching(BASE64)));
  });

  it("handles an empty value", async () => {
    render(component, {props: {obj}});
    await reveal("empty");
    await waitFor(() => expect(screen.getByRole("button", {name: "Hide value for empty"})).toBeTruthy());
    expect(screen.getByText("(empty)")).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", {name: "Copy decoded value for empty"}));
    await waitFor(() => expect(copyText).toHaveBeenCalledWith(""));
  });

  it("reports a failed copy without the value", async () => {
    copyText.mockRejectedValue(new Error("denied"));
    render(component, {props: {obj}});
    await fireEvent.click(screen.getByRole("button", {name: "Copy decoded value for text"}));
    await waitFor(() => expect(notify.error).toHaveBeenCalled());
    expect(JSON.stringify(notify.error.mock.calls)).not.toContain(text);
  });
});
