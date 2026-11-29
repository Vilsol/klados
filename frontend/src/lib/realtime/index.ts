import {httpUrl, serverOrigin} from "../transport/base";
import {RealtimeClient} from "./client";
import {createRealtimeTransport} from "./transport";

let shared: RealtimeClient | undefined;

/** This window's RealtimeClient, created and started on first use. */
export function realtimeClient(): RealtimeClient {
  if (!shared) {
    shared = new RealtimeClient({
      transport: createRealtimeTransport(serverOrigin()),
      label: "window",
      unauthorized: async () => (await fetch(httpUrl("/healthz"), {credentials: "same-origin"})).status === 401,
    });
    shared.start();
  }
  return shared;
}
