// A cluster for the host blocks, in place of a klados server: what a
// cluster.json of the conformance suite describes (PLUGIN_UI.md 14.5),
// answered over the Session, the RPCs and the log and shell sockets.
import {Code, ConnectError, createConnectRouter} from "@connectrpc/connect";
import {createFetchHandler} from "@connectrpc/connect/protocol";
import {parseLogLine} from "@klados/ui";
import {ExecService} from "../../../../../gen/klados/v1/exec_pb";
import {FilterTerm_Field, SourceState, type ViewQuery} from "../../../../../gen/klados/v1/realtime_pb";
import {ResourceService} from "../../../../../gen/klados/v1/resource_pb";
import {SchemaService} from "../../../../../gen/klados/v1/schema_pb";
import {RealtimeClient} from "../../../../realtime/client";
import {type FakeSession, FakeServer} from "../../../../realtime/__tests__/fake";
import {bytes, FetchResponder, type Obj, sendObject} from "../../../../realtime/__tests__/scripted-objects";
import {type ScriptRow, ScriptedView} from "../../../../realtime/__tests__/scripted-view";
import type {PanelPlace} from "../../blocks/context";

export interface ClusterFixture {
  place?: PanelPlace;
  /** live when left out. Of a cluster that is down, what was seen of it before stays. */
  state?: "live" | "down" | "forbidden" | "syncing";
  /** By GVR. */
  objects?: Record<string, Obj[]>;
  /** By namespace/pod/container. */
  logs?: Record<string, string>;
}

export type RowsOf = (query: ViewQuery) => Promise<ScriptRow[]>;

const STATES = {live: SourceState.LIVE, down: SourceState.DISCONNECTED, forbidden: SourceState.FORBIDDEN, syncing: SourceState.SYNCING};

interface Watch {
  session: FakeSession;
  id: number;
  gvr: string;
  namespace: string;
  name: string;
  includeObject: boolean;
}

interface OpenView {
  session: FakeSession;
  view: ScriptedView;
  gvr: string;
  match: (o: Obj) => boolean;
  fetch: FetchResponder;
}

/** The cells by which the host selects the events of many objects (eval_host.go). */
function eventCell(o: Obj, key: string): string {
  const about = o.involvedObject as {kind: string; apiVersion?: string; uid?: string} | undefined;
  if (key === "cel:self.?type.orValue('')") {
    return String(o.type);
  }
  return key.includes(".?uid") ? (about?.uid ?? "") : `${about?.kind}.${about?.apiVersion?.includes("/") ? about.apiVersion.split("/")[0] : ""}`;
}

export class FixtureCluster {
  readonly client: RealtimeClient;
  readonly objects = new Map<string, Obj[]>();
  /** What is open on the server now. */
  readonly streams = new Map<string, Record<string, unknown>>();
  readonly shells = new Map<string, Record<string, unknown>>();
  readonly sockets = new Set<FixtureSocket>();
  /** Every log stream and shell ever asked for. */
  readonly opened: Record<string, unknown>[] = [];
  /** Requests are refused with this, as while the cluster is down. */
  refuse = "";
  logs: Record<string, string>;
  state: SourceState;

  readonly #server = new FakeServer();
  readonly #watches: Watch[] = [];
  readonly #views: OpenView[] = [];
  readonly #seen = new Map<FakeSession, number>();
  readonly #timer: ReturnType<typeof setInterval>;
  #version = 1n;
  #ids = 0;
  readonly #name: string;
  readonly #rows: RowsOf | undefined;

  /** rows answers the views with their cells, in place of the objects. */
  constructor(fixture: ClusterFixture, rows?: RowsOf) {
    this.#rows = rows;
    this.#name = fixture.place?.context ?? "";
    this.state = STATES[fixture.state ?? "live"];
    this.refuse = fixture.state === "down" ? "the cluster cannot be reached" : "";
    this.logs = fixture.logs ?? {};
    for (const [gvr, list] of Object.entries(fixture.objects ?? {})) {
      this.objects.set(gvr, list);
    }
    this.client = new RealtimeClient({transport: this.#server.transport});
    this.client.start();
    this.#timer = setInterval(() => this.#answer(), 5);
  }

  close(): void {
    clearInterval(this.#timer);
    this.client.close();
  }

  /** Adds or replaces an object; undefined deletes it. */
  put(gvr: string, name: string, obj: Obj | undefined): void {
    const rest = (this.objects.get(gvr) ?? []).filter((o) => o.metadata.name !== name);
    this.objects.set(gvr, obj ? [...rest, obj] : rest);
    this.push();
  }

  setState(state: keyof typeof STATES): void {
    this.state = STATES[state];
    this.push();
  }

  push(): void {
    this.#version++;
    for (const w of this.#watches) {
      this.#sendWatch(w);
    }
    for (const v of this.#views) {
      this.#sendView(v);
    }
  }

  find(gvr: string, namespace: string, name: string): Obj | undefined {
    return this.objects.get(gvr)?.find((o) => o.metadata.name === name && (o.metadata.namespace ?? "") === namespace);
  }

  nextId(kind: string): string {
    return `${this.#name}-${kind}-${++this.#ids}`;
  }

  #sendWatch(w: Watch): void {
    const known = this.state === SourceState.LIVE || this.state === SourceState.DISCONNECTED;
    sendObject(w.session, w.id, {
      object: known ? this.find(w.gvr, w.namespace, w.name) : undefined,
      version: this.#version,
      state: this.state,
      rowsOnly: !w.includeObject,
    });
  }

  #sendView(v: OpenView): void {
    const found = (this.objects.get(v.gvr) ?? []).filter(v.match);
    this.#sendRows(
      v,
      found.map((o) => ({uid: o.metadata.uid, name: o.metadata.name, namespace: o.metadata.namespace, version: this.#version})),
    );
  }

  #sendRows(v: OpenView, rows: ScriptRow[]): void {
    v.view.rows = rows;
    v.session.send({case: "viewStatus", value: {viewId: v.view.viewId, queryRev: 1, state: this.state, synced: v.view.rows.length}});
    if (this.state === SourceState.LIVE || this.state === SourceState.DISCONNECTED) {
      v.view.push();
    }
  }

  #answer(): void {
    for (const session of this.#server.sessions) {
      const from = this.#seen.get(session);
      if (from === undefined) {
        session.welcome();
      }
      const fresh = session.received.slice(from ?? 0);
      this.#seen.set(session, session.received.length);
      for (const {msg} of fresh) {
        if (msg.case === "watchObject") {
          const w = {session, id: msg.value.watchId, ...msg.value} as unknown as Watch;
          this.#watches.push(w);
          this.#sendWatch(w);
        } else if (msg.case === "openView") {
          const q = msg.value.query;
          const uid = q?.fieldSelector.replace("involvedObject.uid=", "");
          const terms = q?.filter?.terms ?? [];
          const match = (o: Obj) =>
            (!uid || (o.involvedObject as {uid?: string} | undefined)?.uid === uid) &&
            (!q?.namespaces.length || q.namespaces.includes(o.metadata.namespace ?? "")) &&
            terms.every(
              (t) =>
                (t.field === FilterTerm_Field.OWNER_UID &&
                  ((o.metadata.ownerReferences ?? []) as {uid: string}[]).some((r) => r.uid === t.value)) ||
                (t.field === FilterTerm_Field.CELL && t.values.includes(eventCell(o, t.key))),
            );
          const view = new ScriptedView(session, msg.value.viewId, []);
          const v = {session, view, gvr: q?.gvr ?? "", match, fetch: new FetchResponder(session, view)};
          this.#views.push(v);
          if (this.#rows && q) {
            void this.#rows(q).then((rows) => this.#sendRows(v, rows));
          } else {
            this.#sendView(v);
          }
        }
      }
      for (const v of this.#views) {
        v.fetch.answer(new Map((this.objects.get(v.gvr) ?? []).map((o) => [o.metadata.uid, {obj: o, version: this.#version}])));
      }
    }
  }
}

type SocketData = {data: unknown};

interface LogsAsked {
  context: string;
  namespace: string;
  name?: string;
  labels?: Record<string, string>;
  container: string;
}

/** The logs of a panel (internal/server/podlogs.go) or a shell: it says what the fixture has for it and stays open. */
export class FixtureSocket {
  static readonly OPEN = 1;
  static clusters: ReadonlyMap<string, FixtureCluster> = new Map();
  readyState = 0;
  binaryType = "arraybuffer";
  readonly sent: unknown[] = [];
  #open: Set<FixtureSocket> | undefined;
  #end: (() => void) | undefined;
  onopen: (() => void) | null = null;
  onmessage: ((e: SocketData) => void) | null = null;
  onclose: ((e: {code: number; reason: string}) => void) | null = null;
  onerror: (() => void) | null = null;

  constructor(readonly url: string) {
    const id = url.split("/").at(-1) ?? "";
    const logs = id === "podlogs";
    const cluster = [...FixtureSocket.clusters.values()].find((c) => c.shells.has(id));
    this.#open = cluster?.sockets;
    this.#open?.add(this);
    setTimeout(() => {
      if (this.readyState !== 0) {
        return;
      }
      this.readyState = FixtureSocket.OPEN;
      this.onopen?.();
      if (!logs) {
        this.say("/ # ");
      }
    });
  }

  say(text: string): void {
    const {buffer} = new TextEncoder().encode(text);
    this.onmessage?.({data: buffer});
  }

  send(data: unknown): void {
    this.sent.push(typeof data === "string" ? data : new TextDecoder().decode(data as Uint8Array));
    if (this.url.endsWith("/podlogs") && this.sent.length === 1) {
      this.#readLogs(JSON.parse(this.sent[0] as string));
    }
  }

  #readLogs(asked: LogsAsked): void {
    const cluster = FixtureSocket.clusters.get(asked.context);
    if (!cluster) {
      return;
    }
    const id = cluster.nextId("log");
    cluster.streams.set(id, {...asked});
    cluster.opened.push({...asked});
    this.#open = cluster.sockets;
    this.#open.add(this);
    this.#end = () => cluster.streams.delete(id);
    const pods = (cluster.objects.get("core.v1.pods") ?? []).filter(({metadata: m}) => {
      const labels = m.labels as Record<string, string> | undefined;
      return m.namespace === asked.namespace && (asked.name ? m.name === asked.name : Object.entries(asked.labels ?? {}).every(([k, v]) => labels?.[k] === v));
    });
    const sources = pods.flatMap((p) => {
      const names = ((p.spec as {containers?: {name: string}[]} | undefined)?.containers ?? []).map((c) => c.name);
      return (asked.container ? [asked.container] : names).map((container) => ({pod: p.metadata.name, container}));
    });
    const lines = sources.flatMap(({pod, container}, i) => {
      const text = cluster.logs[`${asked.namespace}/${pod}/${container}`] ?? "";
      return text.split("\n").filter((l) => l).map((l) => ({...parseLogLine(l), i})).map((l) => ({f: l.i + 1, t: l.time, x: l.text}));
    });
    const text = cluster.refuse ? "The cluster does not answer. The log goes on when it is back" : lines.length > 0 ? "" : "Nothing was written yet";
    this.tell({
      sources: sources.map((held, i) => ({from: i + 1, held})),
      puts: cluster.refuse ? [] : [{at: "end", lines}],
      state: {text, tone: cluster.refuse ? "bad" : undefined, pods: asked.name ? undefined : `${pods.length} ${pods.length === 1 ? "pod" : "pods"}`},
    });
  }

  tell(message: unknown): void {
    this.onmessage?.({data: JSON.stringify(message)});
  }

  close(): void {
    this.readyState = 3;
    this.#open?.delete(this);
    this.#end?.();
  }

  addEventListener(): void {
    // xterm's addons are not attached to it
  }
}

/** Points the app's RPCs and sockets at the cluster that owns the context, for as long as the page or test lives. */
export function installClusters(byContext: Map<string, FixtureCluster>): void {
  FixtureSocket.clusters = byContext;
  const of = (context: string): FixtureCluster => {
    const c = byContext.get(context);
    if (!c) {
      throw new ConnectError(`context "${context}" is not loaded`, Code.NotFound);
    }
    if (c.refuse) {
      throw new ConnectError(c.refuse, Code.Unavailable);
    }
    return c;
  };
  const read = (r: {context: string; gvr: string; namespace: string; name: string}) => {
    const obj = of(r.context).find(r.gvr, r.namespace, r.name);
    if (!obj) {
      throw new ConnectError(`${r.name} not found`, Code.NotFound);
    }
    return {resultJson: bytes(obj)};
  };
  const closeIn = (what: "shells", id: string) => {
    for (const c of byContext.values()) {
      c[what].delete(id);
    }
    return {};
  };
  const router = createConnectRouter()
    .service(ResourceService, {
      getResource: read,
      getResourceRaw: read,
      listResourcesWithVersion: (r) => ({
        itemsJson: bytes((of(r.context).objects.get(r.gvr) ?? []).filter((o) => o.metadata.namespace === r.namespace)),
      }),
    })
    .service(ExecService, {
      openExecSession: (r) => {
        const c = of(r.context);
        const sessionId = c.nextId("exec");
        const shell = {namespace: r.namespace, podName: r.podName, container: r.container, shell: r.shell};
        c.shells.set(sessionId, shell);
        c.opened.push(shell);
        return {sessionId};
      },
      closeExecSession: (r) => closeIn("shells", r.sessionId),
    })
    .service(SchemaService, {getSchema: () => ({resultJson: bytes({})})});
  const handlers = new Map(router.handlers.map((h) => [h.requestPath, createFetchHandler(h)]));
  globalThis.fetch = async (input, init) => {
    const request = new Request(input, init);
    const handler = handlers.get(new URL(request.url).pathname);
    return handler ? handler(request) : new Response(null, {status: 404});
  };
  globalThis.WebSocket = FixtureSocket as unknown as typeof WebSocket;
}
