import {Code, ConnectError} from "@connectrpc/connect";

/** The text the server sent with an RPC error, without connect's "[code]" prefix. */
export function serverMessage(e: unknown): string {
  if (e instanceof ConnectError) {
    if (e.rawMessage) {
      return e.rawMessage;
    }
    return e.code === Code.Unknown ? "Request failed" : `Request failed: ${Code[e.code]}`;
  }
  return e instanceof Error ? e.message : String(e);
}
