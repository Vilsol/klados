// Connect clients for every klados.v1 service, plus helpers shared by the
// bindings facade. Generated schemas live in src/gen (run `buf generate`).

import type { DescService } from "@bufbuild/protobuf";
import { createClient, type Client } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";

import { serverOrigin } from "./base";
import { plainErrorMessages } from "./errors";
import { AppService } from "../../gen/klados/v1/app_pb";
import { ClusterService } from "../../gen/klados/v1/cluster_pb";
import { ConfigService } from "../../gen/klados/v1/config_pb";
import { DrainService } from "../../gen/klados/v1/drain_pb";
import { EventService } from "../../gen/klados/v1/event_pb";
import { ExecService } from "../../gen/klados/v1/exec_pb";
import { LogService } from "../../gen/klados/v1/log_pb";
import { MetricsService } from "../../gen/klados/v1/metrics_pb";
import { PluginService } from "../../gen/klados/v1/plugin_pb";
import { PortForwardService } from "../../gen/klados/v1/portforward_pb";
import { ResourceService } from "../../gen/klados/v1/resource_pb";
import { SchemaService } from "../../gen/klados/v1/schema_pb";
import { VolumeBrowserService } from "../../gen/klados/v1/volumebrowser_pb";
import { WindowService } from "../../gen/klados/v1/window_pb";
import type * as rpc from "../../api/rpc";

// Binary framing keeps the JSON-bytes payloads (resource lists, watch
// batches) untouched on the wire — no base64 detour, no double encoding.
const transport = createConnectTransport({
	baseUrl: serverOrigin(),
	useBinaryFormat: true,
	interceptors: [plainErrorMessages],
});

declare const json: unique symbol;

/** The JSON of a T, as a `bytes *_json` field carries it. */
export type Json<T> = Uint8Array<ArrayBuffer> & { readonly [json]: T };

type JsonFields<M, F> = { [K in keyof F & keyof M]: Json<F[K]> };

/** A client that knows what is in the JSON fields of its RPCs, F (api/rpc.ts). */
type JsonClient<S extends DescService, F> = {
	[M in keyof Client<S>]: M extends keyof F
		? Client<S>[M] extends (request: infer I, options?: infer O) => Promise<infer R>
			? (request: I & Partial<JsonFields<I, F[M]>>, options?: O) => Promise<R & JsonFields<R, F[M]>>
			: never
		: Client<S>[M];
};

const jsonClient = <F>() => <S extends DescService>(service: S) => createClient(service, transport) as JsonClient<S, F>;

export const app = jsonClient<rpc.AppService>()(AppService);
export const cluster = jsonClient<rpc.ClusterService>()(ClusterService);
export const configSvc = jsonClient<rpc.ConfigService>()(ConfigService);
export const drain = createClient(DrainService, transport);
export const events = createClient(EventService, transport);
export const exec = createClient(ExecService, transport);
export const log = createClient(LogService, transport);
export const metrics = jsonClient<rpc.MetricsService>()(MetricsService);
export const plugin = jsonClient<rpc.PluginService>()(PluginService);
export const portforward = jsonClient<rpc.PortForwardService>()(PortForwardService);
export const resource = jsonClient<rpc.ResourceService>()(ResourceService);
export const schema = jsonClient<rpc.SchemaService>()(SchemaService);
export const volumebrowser = jsonClient<rpc.VolumeBrowserService>()(VolumeBrowserService);
export const window = createClient(WindowService, transport);

const decoder = new TextDecoder();
const encoder = new TextEncoder();

/** The value in a `bytes *_json` field; an empty one, where T has null, is null. */
export function fromJsonBytes<T>(data: Json<T>): T;
/** The same of a field that api/rpc.ts knows nothing of. */
export function fromJsonBytes(data: Uint8Array): unknown;
export function fromJsonBytes(data: Uint8Array): unknown {
	return JSON.parse(data.length === 0 ? "null" : decoder.decode(data));
}

/** A value for a `bytes *_json` field; nothing makes an empty one. */
export function toJsonBytes<T>(value: T): Json<T> {
	return encoder.encode(value === undefined || value === null ? "" : JSON.stringify(value)) as Json<T>;
}
