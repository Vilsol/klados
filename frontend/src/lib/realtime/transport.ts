// The one place the frontend touches connect-bidi-web: the WebSocket
// transport the RealtimeService client uses, and nothing else. Its Go
// counterpart is internal/realtime/transport; the contract test in
// __tests__/session.contract.ts runs this file against the Go server.

import type {Transport} from "@connectrpc/connect";
import {createConnectWebSocketTransport} from "@sudorandom/connect-bidi-web";

/**
 * A transport for RealtimeService only. The library dials `/websocket` under
 * baseUrl; each Session gets its own socket, closed when the Session ends.
 */
export function createRealtimeTransport(baseUrl: string): Transport {
  return createConnectWebSocketTransport({baseUrl, useBinaryFormat: true, connectionPerStream: true});
}
