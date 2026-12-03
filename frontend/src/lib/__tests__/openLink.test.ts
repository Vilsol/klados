import {Code, ConnectError} from "@connectrpc/connect";
import {afterEach, describe, expect, it, vi} from "vitest";

const runtime = vi.hoisted(() => ({OpenURL: vi.fn()}));
vi.mock("@wailsio/runtime", () => ({
  Browser: {OpenURL: runtime.OpenURL},
  Events: {On: vi.fn(() => vi.fn()), Off: vi.fn(), Emit: vi.fn()},
}));

const {openLink} = await import("$lib/utils/links");
const {notificationStore} = await import("$lib/stores/notification.svelte");

afterEach(() => {
  notificationStore.notifications = [];
  vi.clearAllMocks();
});

describe("openLink", () => {
  it("opens the link and says nothing when it works", async () => {
    runtime.OpenURL.mockResolvedValue(undefined);
    await openLink("https://app.example.com");
    expect(runtime.OpenURL).toHaveBeenCalledWith("https://app.example.com");
    expect(notificationStore.notifications).toEqual([]);
  });

  it("reports a link the server refused with its message, and never rejects", async () => {
    runtime.OpenURL.mockRejectedValue(new ConnectError('only http and https links can be opened, not "file"', Code.InvalidArgument));
    await expect(openLink("file:///etc/passwd")).resolves.toBeUndefined();
    expect(notificationStore.notifications).toMatchObject([
      {type: "error", message: "The link was refused", details: 'only http and https links can be opened, not "file"'},
    ]);
  });

  it("reports any other failure without the link itself, which may hold credentials", async () => {
    runtime.OpenURL.mockRejectedValue(new ConnectError("xdg-open: not found", Code.Unknown));
    await openLink("https://user:secret@example.com");
    expect(notificationStore.notifications).toMatchObject([{type: "error", message: "Could not open the link", details: "xdg-open: not found"}]);
    expect(JSON.stringify(notificationStore.notifications)).not.toContain("secret");
  });
});
