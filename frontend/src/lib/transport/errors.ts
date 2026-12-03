// Errors from the facade carry the Connect code the server chose; the
// resource handler maps Kubernetes API errors onto codes of the same meaning
// (internal/server/resource_errors.go). Branch on the code, never on text.

import {Code, ConnectError, type Interceptor} from "@connectrpc/connect";
import {serverMessage} from "$lib/utils/errors";

export {Code};

/** The Connect code a failed RPC answered with; undefined for an error raised in the browser. */
export function rpcCode(e: unknown): Code | undefined {
  return e instanceof ConnectError ? e.code : undefined;
}

/** A replace lost to a newer version of the object: the API server's 409 Conflict arrives as Aborted. */
export function isConflict(e: unknown): boolean {
  return rpcCode(e) === Code.Aborted;
}

/**
 * Gives a failed call the server's text as its message. connect-es prefixes
 * it with the code name ("[unknown] ..."), which every toast built from
 * e.message or String(e) showed; the code stays on e.code.
 */
export const plainErrorMessages: Interceptor = (next) => async (req) => {
  try {
    return await next(req);
  } catch (e) {
    const err = ConnectError.from(e);
    err.message = serverMessage(err);
    throw err;
  }
};
