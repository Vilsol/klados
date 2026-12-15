import {describe, expect, it} from "vitest";
import {Code, ConnectError} from "@connectrpc/connect";
import {CONTEXT_GONE_MESSAGE, serverMessage} from "$lib/utils/errors";

describe("serverMessage", () => {
  it("never shows the id of a context that is not loaded", () => {
    expect(serverMessage(new ConnectError('context "k3f2a91c04e" is not loaded', Code.NotFound))).toBe(CONTEXT_GONE_MESSAGE);
  });

  it("keeps other not-found messages and other codes as the server sent them", () => {
    expect(serverMessage(new ConnectError('pods "web" not found', Code.NotFound))).toBe('pods "web" not found');
    expect(serverMessage(new ConnectError('context "x" is not loaded', Code.Internal))).toBe('context "x" is not loaded');
    expect(serverMessage(new ConnectError("", Code.Unavailable))).toBe("Request failed: Unavailable");
  });
});
