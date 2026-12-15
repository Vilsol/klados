import {Code, ConnectError} from "@connectrpc/connect";

// The handler boundary's answer for a context reference no loaded context
// has; its quoted reference is an id, which the UI never shows.
const CONTEXT_NOT_LOADED = /^context ".*" is not loaded$/;
// The same answer as plain text: the body of an HTTP route's 404, or a
// ConnectError's message that kept its "[not_found]" prefix.
const CONTEXT_NOT_LOADED_TEXT = /^(\[not_found\] )?context ".*" is not loaded$/;

export const CONTEXT_GONE_MESSAGE = "This cluster is no longer in your kubeconfig files";

/** The text the server sent with an RPC error, without connect's "[code]" prefix. */
export function serverMessage(e: unknown): string {
  if (e instanceof ConnectError) {
    if (e.code === Code.NotFound && CONTEXT_NOT_LOADED.test(e.rawMessage)) {
      return CONTEXT_GONE_MESSAGE;
    }
    if (e.rawMessage) {
      return e.rawMessage;
    }
    return e.code === Code.Unknown ? "Request failed" : `Request failed: ${Code[e.code]}`;
  }
  const text = e instanceof Error ? e.message : String(e);
  return CONTEXT_NOT_LOADED_TEXT.test(text) ? CONTEXT_GONE_MESSAGE : text;
}
