import {getContext, setContext} from "svelte";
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
      unauthorized: async () => (await fetch(httpUrl("/healthz"), {credentials: "same-origin", signal: AbortSignal.timeout(5000)})).status === 401,
    });
    shared.start();
  }
  return shared;
}

const CLIENT_KEY = Symbol("klados:realtime-client");

/** Makes client the RealtimeClient of every component below the caller (tests inject a scripted one). */
export function provideClient(client: RealtimeClient): void {
  setContext(CLIENT_KEY, client);
}

/** The client a component above provided, else this window's. Call during component init. */
export function contextClient(): RealtimeClient {
  return getContext<RealtimeClient | undefined>(CLIENT_KEY) ?? realtimeClient();
}
