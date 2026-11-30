import {ConnectError} from "@connectrpc/connect";

/** The text the server sent with an RPC error, without connect's "[code]" prefix. */
export function serverMessage(e: unknown): string {
  if (e instanceof ConnectError) {
    return e.rawMessage;
  }
  return e instanceof Error ? e.message : String(e);
}
