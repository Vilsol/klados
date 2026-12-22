// RealtimeClient owns one window's Session (docs/REALTIME_REDESIGN.md,
// sections 7 and 10.1): connection lifecycle, reconnect with backoff and
// replay, dispatch by subscription id with every callback isolated, and
// credit acks from animation frames.

import {create, type MessageInitShape, toBinary} from "@bufbuild/protobuf";
import {type Client, Code, ConnectError, createClient, type Transport} from "@connectrpc/connect";
import {
  type ClientMessage,
  ClientMessageSchema,
  type ErrorCode,
  type Limits,
  type FacetRequestSchema,
  type FacetResult,
  type FetchedObject,
  type ObjectEvents,
  type ObjectKey,
  type ObjectState,
  type OpenPanelSchema,
  type PanelHostSchema,
  type PanelState,
  RealtimeService,
  type ServerMessage,
  type SubError,
  SubKind,
  type TopicEvents,
  type ViewQuerySchema,
  type ViewStatus,
  type WatchObjectSchema,
  type WatchObjectsSchema,
  type Welcome,
  type WindowSchema,
  type WindowState,
} from "../../gen/klados/v1/realtime_pb";
import {diagLog} from "./diag";

export const PROTOCOL_VERSION = 1;

export type ConnectionState = "connecting" | "live" | "reconnecting" | "failed" | "closed";

export type ViewQueryInit = MessageInitShape<typeof ViewQuerySchema>;
export type WindowInit = MessageInitShape<typeof WindowSchema>;
export type WatchObjectInit = Omit<MessageInitShape<typeof WatchObjectSchema>, "watchId" | "$typeName">;
export type FacetRequestInit = MessageInitShape<typeof FacetRequestSchema>;

/** Timing hooks; tests substitute fakes. */
export interface Scheduler {
  /** Runs cb on the next animation frame. Acks ride this, so a hidden window stops acking. */
  frame(cb: () => void): void;
  /** Returns a cancel function. */
  setTimeout(cb: () => void, ms: number): () => void;
  now(): number;
}

export const browserScheduler: Scheduler = {
  frame: (cb) => {
    requestAnimationFrame(() => cb());
  },
  setTimeout: (cb, ms) => {
    const handle = setTimeout(cb, ms);
    return () => clearTimeout(handle);
  },
  now: () => Date.now(),
};

export interface RealtimeClientOptions {
  transport: Transport;
  /** Shows up in server logs ("main", "panel:<id>"). */
  label?: string;
  /** Requested credit in bytes; 0 asks for the server default. */
  creditBytes?: number;
  /**
   * Resolves true when the server rejects this window's token. A WebSocket
   * upgrade hides the HTTP status, so after a failed connect the client asks
   * this and stops retrying on true.
   */
  unauthorized?: () => Promise<boolean>;
  scheduler?: Scheduler;
  backoff?: {initialMs: number; maxMs: number};
  random?: () => number;
}

export interface ViewHandlers {
  /** A new Session starts: the view's row cache is void and row ids restart. */
  reset?(): void;
  status?(status: ViewStatus): void;
  window?(state: WindowState): void;
  /** The server closed the view; the handle is dead. */
  error?(error: SubError): void;
}

export type WatchObjectsInit = Omit<MessageInitShape<typeof WatchObjectsSchema>, "streamId" | "$typeName">;

/** A frontend plugin's object stream (Welcome feature "object_stream"). */
export interface ObjectStreamHandlers {
  /** A new Session replays the snapshot: drop everything received so far. */
  reset?(): void;
  events?(events: ObjectEvents): void;
  /** Refused (permission) or past the server's object cap; the stream is closed. */
  error?(error: SubError): void;
}

export type OpenPanelInit = Omit<MessageInitShape<typeof OpenPanelSchema>, "panelId" | "$typeName">;

/** What the window contributes to a panel: selected namespaces, locale, whether it is off screen. */
export type PanelHostInit = Omit<MessageInitShape<typeof PanelHostSchema>, "$typeName">;

/** A plugin UI panel (Welcome feature "panels"; docs/PLUGIN_UI.md 3.6 and 3.11). */
export interface PanelHandlers {
  /** A new Session opens the panel again; its next state is a full one. */
  reset?(): void;
  /** The panel was opened on a Session that has nothing of its forms. */
  opened?(): void;
  /** The panel's whole current state; latest wins. */
  state?(state: PanelState): void;
  /** The server refused the panel or ended it (context, plugin or template gone); the handle is dead. */
  error?(error: SubError): void;
  /**
   * The server cannot show panels this window draws (an older klados, or
   * another model major). Nothing is sent; a later Session that can is
   * opened as usual.
   */
  unavailable?(reason: string): void;
}

export interface WatchHandlers {
  reset?(): void;
  state?(state: ObjectState): void;
  error?(error: SubError): void;
}

export interface TopicHandlers {
  /** The subscription is active; refetch now (also after every reconnect). */
  subscribed?(): void;
  events?(events: TopicEvents): void;
  /**
   * Events were dropped. The subscription re-subscribes itself on the next
   * animation frame (so a hidden window does not loop) and then calls
   * subscribed, which is where consumers refetch.
   */
  overflow?(): void;
  error?(error: SubError): void;
}

/** A subscription or request the server refused or closed. */
export class SubscriptionError extends Error {
  constructor(
    readonly code: ErrorCode,
    message: string,
  ) {
    super(message);
    this.name = "SubscriptionError";
  }
}

const DEFAULT_HEARTBEAT_TIMEOUT_MS = 45_000;
const DEFAULT_MAX_MESSAGE_BYTES = 1 << 20;
const DEFAULT_BACKOFF = {initialMs: 250, maxMs: 5000};

type Msg = ServerMessage["msg"];

interface Subscription {
  readonly kind: SubKind;
  readonly id: number;
  open(): ClientMessage;
  reset(): void;
  /** open() was sent on a new Session. */
  opened?(): void;
  dispatch(msg: Msg): void;
  fail(error: SubError): void;
  /** Why a server with these Welcome.features cannot serve it; undefined when it can. */
  unsupported?(features: readonly string[]): string | undefined;
  unavailable?(reason: string): void;
}

interface PendingRequest {
  readonly viewId: number;
  dispatch(msg: Msg): void;
  fail(err: Error): void;
}

function safely<A extends unknown[]>(fn: ((...args: A) => void) | undefined, ...args: A): void {
  if (!fn) {
    return;
  }
  try {
    fn(...args);
  } catch (err) {
    // biome-ignore lint/suspicious/noConsole: main.ts forwards console output to the server log
    console.error("realtime: subscriber callback threw", err);
  }
}

function clientMessage(msg: MessageInitShape<typeof ClientMessageSchema>["msg"]): ClientMessage {
  return create(ClientMessageSchema, {msg});
}

/**
 * The Session's request stream: messages pushed in, sent in order. It is its
 * own iterator, so when the call's signal aborts, connect-es throws into the
 * very iterator the transport is reading. connect-bidi-web ignores the signal
 * itself; that throw is what makes it reset the stream and close the socket.
 */
class Outbox implements AsyncIterableIterator<ClientMessage> {
  private readonly items: ClientMessage[] = [];
  private waiting: {resolve: (r: IteratorResult<ClientMessage>) => void; reject: (err: unknown) => void} | undefined;
  private closed = false;
  private failure: {err: unknown} | undefined;

  push(msg: ClientMessage): void {
    if (this.closed) {
      return;
    }
    const waiting = this.waiting;
    if (waiting) {
      this.waiting = undefined;
      waiting.resolve({value: msg, done: false});
      return;
    }
    this.items.push(msg);
  }

  close(): void {
    this.closed = true;
    const waiting = this.waiting;
    this.waiting = undefined;
    waiting?.resolve({value: undefined, done: true});
  }

  next(): Promise<IteratorResult<ClientMessage>> {
    const item = this.items.shift();
    if (item) {
      return Promise.resolve({value: item, done: false});
    }
    if (this.failure) {
      return Promise.reject(this.failure.err);
    }
    if (this.closed) {
      return Promise.resolve({value: undefined, done: true});
    }
    return new Promise((resolve, reject) => {
      this.waiting = {resolve, reject};
    });
  }

  return(): Promise<IteratorResult<ClientMessage>> {
    this.close();
    return Promise.resolve({value: undefined, done: true});
  }

  throw(err: unknown): Promise<IteratorResult<ClientMessage>> {
    this.failure = {err};
    this.closed = true;
    this.items.length = 0;
    const waiting = this.waiting;
    this.waiting = undefined;
    waiting?.reject(err);
    return Promise.resolve({value: undefined, done: true});
  }

  [Symbol.asyncIterator](): this {
    return this;
  }
}

interface Connection {
  readonly outbox: Outbox;
  readonly abort: AbortController;
  live: boolean;
  lastSeq: bigint;
  applied: bigint;
  acked: bigint;
  ackScheduled: boolean;
  lastMessageAt: number;
  heartbeatTimeoutMs: number;
  maxMessageBytes: number;
  failure: ConnectError | undefined;
  cancelTimer: (() => void) | undefined;
  openedAt: number;
}

export class RealtimeClient {
  private readonly rpc: Client<typeof RealtimeService>;
  private readonly scheduler: Scheduler;
  private readonly backoff: {initialMs: number; maxMs: number};
  private readonly random: () => number;
  private readonly listeners = new Set<(state: ConnectionState) => void>();
  private readonly subs = new Map<string, Subscription>();
  private readonly requests = new Map<number, PendingRequest>();
  private conn: Connection | undefined;
  private current: ConnectionState = "connecting";
  private started = false;
  private closed = false;
  private wakeBackoff: (() => void) | undefined;
  private nextId = 0;
  private maxMessageBytes = DEFAULT_MAX_MESSAGE_BYTES;
  private welcome: Welcome | undefined;
  private failure: ConnectError | undefined;

  constructor(private readonly opts: RealtimeClientOptions) {
    this.rpc = createClient(RealtimeService, opts.transport);
    this.scheduler = opts.scheduler ?? browserScheduler;
    this.backoff = opts.backoff ?? DEFAULT_BACKOFF;
    this.random = opts.random ?? Math.random;
  }

  get state(): ConnectionState {
    return this.current;
  }

  /**
   * Why the last Session ended, until the next one reaches Welcome; lets the
   * UI tell "too many sessions" (resource_exhausted) from a network drop.
   */
  get lastError(): ConnectError | undefined {
    return this.failure;
  }

  /** The limits of the last Session that reached Welcome; undefined before. */
  get limits(): Limits | undefined {
    return this.welcome?.limits;
  }

  /** The credit the server granted, in bytes; 0 before the first Welcome. */
  get creditBytes(): number {
    return Number(this.welcome?.creditBytes ?? 0n);
  }

  /** Additive server features (Welcome.features). */
  hasFeature(name: string): boolean {
    return this.welcome?.features.includes(name) ?? false;
  }

  /** The id of the last Session that reached Welcome; "" before. */
  get sessionId(): string {
    return this.welcome?.sessionId ?? "";
  }

  /** The server logs at debug level, so rt.fe.* diagnostics are worth sending (diag.ts). */
  get debugLog(): boolean {
    return this.#debugLog;
  }

  #debugLog = false;

  /** Calls listener on every state change; returns an unsubscribe function. */
  onState(listener: (state: ConnectionState) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  start(): void {
    if (this.started) {
      return;
    }
    this.started = true;
    void this.run();
  }

  close(): void {
    if (this.closed) {
      return;
    }
    this.closed = true;
    this.conn?.abort.abort();
    this.wakeBackoff?.();
    this.setState("closed");
  }

  openView(query: ViewQueryInit, window: WindowInit, handlers: ViewHandlers): ViewHandle {
    const view = new ViewHandle(this, ++this.nextId, query, window, handlers);
    this.add(view);
    return view;
  }

  /** Needs the "object_stream" feature (hasFeature). */
  watchObjects(target: WatchObjectsInit, handlers: ObjectStreamHandlers): ObjectStreamHandle {
    const stream = new ObjectStreamHandle(this, ++this.nextId, target, handlers);
    this.add(stream);
    return stream;
  }

  /** Opens a plugin UI panel; without the "panels" feature it reports unavailable instead of waiting. */
  openPanel(target: OpenPanelInit, handlers: PanelHandlers): PanelHandle {
    const panel = new PanelHandle(this, ++this.nextId, target, handlers);
    this.add(panel);
    return panel;
  }

  watchObject(target: WatchObjectInit, handlers: WatchHandlers): WatchHandle {
    const watch = new WatchHandle(this, ++this.nextId, target, handlers);
    this.add(watch);
    return watch;
  }

  subscribeTopics(topics: string[], handlers: TopicHandlers): TopicSubscription {
    const sub = new TopicSubscription(this, ++this.nextId, topics, handlers);
    this.add(sub);
    return sub;
  }

  /** Freezes a range of the view's order into object keys (bulk actions). */
  resolveKeys(view: ViewHandle, offset = 0, limit = 0): Promise<ObjectKey[]> {
    const keys: ObjectKey[] = [];
    return this.request(
      view.id,
      (requestId) =>
        clientMessage({
          case: "resolveKeys",
          value: {requestId, viewId: view.id, queryRev: view.queryRev, offset, limit},
        }),
      (msg, done) => {
        if (msg.case !== "keysPage") {
          return;
        }
        keys.push(...msg.value.keys);
        if (msg.value.last) {
          done(keys);
        }
      },
    );
  }

  /** Full stripped objects for rows the view has sent. */
  fetchObjects(view: ViewHandle, rowIds: number[]): Promise<FetchedObject[]> {
    const objects: FetchedObject[] = [];
    return this.request(
      view.id,
      (requestId) => clientMessage({case: "fetchObjects", value: {requestId, viewId: view.id, rowIds}}),
      (msg, done) => {
        if (msg.case !== "objectsPage") {
          return;
        }
        objects.push(...msg.value.objects);
        if (msg.value.last) {
          done(objects);
        }
      },
    );
  }

  getFacets(view: ViewHandle, facets: FacetRequestInit[]): Promise<FacetResult[]> {
    return this.request(
      view.id,
      (requestId) => clientMessage({case: "getFacets", value: {requestId, viewId: view.id, facets}}),
      (msg, done) => {
        if (msg.case === "facets" && msg.value.last) {
          done(msg.value.results);
        }
      },
    );
  }

  /** @internal Sends msg on the live Session; replay covers it otherwise. */
  send(msg: ClientMessage): void {
    const conn = this.conn;
    if (conn?.live) {
      conn.outbox.push(msg);
    }
  }

  /** @internal Whether the server of the live Session has the feature. */
  supports(feature: string): boolean {
    return this.conn?.live === true && this.welcome?.features.includes(feature) === true;
  }

  /** @internal The most bytes one message can carry beside its few other fields. */
  get maxPartBytes(): number {
    return this.maxMessageBytes - 1024;
  }

  /** @internal Throws when msg exceeds the server's message size limit. */
  checkSize(msg: ClientMessage): void {
    const size = toBinary(ClientMessageSchema, msg).byteLength;
    if (size > this.maxMessageBytes) {
      throw new RangeError(`realtime message of ${size} bytes exceeds the ${this.maxMessageBytes} byte limit`);
    }
  }

  /** @internal */
  remove(kind: SubKind, id: number): void {
    this.subs.delete(`${kind}:${id}`);
  }

  private add(sub: Subscription): void {
    this.checkSize(sub.open());
    this.subs.set(`${sub.kind}:${sub.id}`, sub);
    if (this.conn?.live && this.refuses(sub)) {
      return;
    }
    this.send(sub.open());
  }

  /** Tells sub, and returns true, when the live Session's server cannot serve it. */
  private refuses(sub: Subscription): boolean {
    const reason = sub.unsupported?.(this.welcome?.features ?? []);
    if (reason === undefined) {
      return false;
    }
    sub.unavailable?.(reason);
    return true;
  }

  /** @internal Rejects every pending request of a view that closed. */
  failViewRequests(viewId: number, err: Error): void {
    for (const request of [...this.requests.values()]) {
      if (request.viewId === viewId) {
        request.fail(err);
      }
    }
  }

  /** @internal Runs cb on the next animation frame. */
  onFrame(cb: () => void): void {
    this.scheduler.frame(cb);
  }

  private request<T>(
    viewId: number,
    build: (requestId: number) => ClientMessage,
    onPage: (msg: Msg, done: (value: T) => void) => void,
  ): Promise<T> {
    const id = ++this.nextId;
    const msg = build(id);
    this.checkSize(msg);
    if (!this.conn?.live) {
      return Promise.reject(new ConnectError("realtime session is not live", Code.Unavailable));
    }
    return new Promise<T>((resolve, reject) => {
      this.requests.set(id, {
        viewId,
        dispatch: (page) =>
          onPage(page, (value) => {
            this.requests.delete(id);
            resolve(value);
          }),
        fail: (err) => {
          this.requests.delete(id);
          reject(err);
        },
      });
      this.send(msg);
    });
  }

  private setState(state: ConnectionState): void {
    if (this.current === state) {
      return;
    }
    this.current = state;
    for (const listener of this.listeners) {
      safely(listener, state);
    }
  }

  private async run(): Promise<void> {
    let attempt = 0;
    while (!this.closed) {
      const started = this.scheduler.now();
      const {wasLive, failure} = await this.connectOnce();
      this.failure = failure;
      if (this.#debugLog) {
        diagLog("rt.fe.session.end", {
          session: this.sessionId,
          was_live: wasLive,
          code: failure ? Code[failure.code] : "",
          error: failure?.rawMessage ?? "",
          duration_ms: Math.round(this.scheduler.now() - started),
          closed: this.closed,
        });
      }
      if (this.closed) {
        return;
      }
      if (failure?.code === Code.FailedPrecondition) {
        // biome-ignore lint/suspicious/noConsole: main.ts forwards console output to the server log
        console.error("realtime: server refused the protocol; reload the window", failure);
        this.setState("failed");
        return;
      }
      if (wasLive) {
        attempt = 0;
      } else if (await this.isUnauthorized()) {
        this.setState("failed");
        return;
      }
      this.setState("reconnecting");
      const base = Math.min(this.backoff.maxMs, this.backoff.initialMs * 2 ** attempt);
      attempt++;
      const delay = base / 2 + (this.random() * base) / 2;
      if (this.#debugLog) {
        diagLog("rt.fe.session.reconnect", {session: this.sessionId, attempt, delay_ms: Math.round(delay)});
      }
      await new Promise<void>((resolve) => {
        const cancel = this.scheduler.setTimeout(resolve, delay);
        this.wakeBackoff = () => {
          cancel();
          resolve();
        };
      });
      this.wakeBackoff = undefined;
    }
  }

  private async isUnauthorized(): Promise<boolean> {
    if (!this.opts.unauthorized) {
      return false;
    }
    try {
      return await this.opts.unauthorized();
    } catch {
      return false;
    }
  }

  private async connectOnce(): Promise<{wasLive: boolean; failure: ConnectError | undefined}> {
    const conn: Connection = {
      openedAt: this.scheduler.now(),
      outbox: new Outbox(),
      abort: new AbortController(),
      live: false,
      lastSeq: 0n,
      applied: 0n,
      acked: 0n,
      ackScheduled: false,
      lastMessageAt: this.scheduler.now(),
      heartbeatTimeoutMs: DEFAULT_HEARTBEAT_TIMEOUT_MS,
      maxMessageBytes: DEFAULT_MAX_MESSAGE_BYTES,
      failure: undefined,
      cancelTimer: undefined,
    };
    this.conn = conn;
    conn.outbox.push(
      clientMessage({
        case: "hello",
        value: {
          protocolVersion: PROTOCOL_VERSION,
          creditBytes: BigInt(this.opts.creditBytes ?? 0),
          clientLabel: this.opts.label ?? "",
        },
      }),
    );
    this.watchHeartbeat(conn);
    try {
      for await (const msg of this.rpc.session(conn.outbox, {signal: conn.abort.signal})) {
        if (!this.receive(conn, msg)) {
          break;
        }
      }
    } catch (err) {
      conn.failure ??= ConnectError.from(err);
    } finally {
      conn.cancelTimer?.();
      conn.outbox.close();
      conn.abort.abort();
      if (this.conn === conn) {
        this.conn = undefined;
      }
      const ended = new ConnectError("realtime session ended", Code.Unavailable);
      for (const request of [...this.requests.values()]) {
        request.fail(ended);
      }
    }
    return {wasLive: conn.live, failure: conn.failure};
  }

  /** (Re)arms the check that drops a Session the server has gone silent on. */
  private watchHeartbeat(conn: Connection): void {
    conn.cancelTimer?.();
    const silent = this.scheduler.now() - conn.lastMessageAt;
    if (silent >= conn.heartbeatTimeoutMs) {
      conn.failure = new ConnectError("realtime heartbeat timeout", Code.DeadlineExceeded);
      conn.abort.abort();
      return;
    }
    conn.cancelTimer = this.scheduler.setTimeout(() => this.watchHeartbeat(conn), Math.max(conn.heartbeatTimeoutMs - silent, 50));
  }

  /** Applies one ServerMessage; false ends the Session. */
  private receive(conn: Connection, msg: ServerMessage): boolean {
    conn.lastMessageAt = this.scheduler.now();
    if (msg.seq !== conn.lastSeq + 1n) {
      conn.failure = new ConnectError(`realtime seq ${msg.seq} after ${conn.lastSeq}`, Code.DataLoss);
      return false;
    }
    conn.lastSeq = msg.seq;
    this.apply(conn, msg);
    conn.applied = msg.seq;
    this.scheduleAck(conn);
    return true;
  }

  private apply(conn: Connection, msg: ServerMessage): void {
    const m = msg.msg;
    switch (m.case) {
      case "welcome": {
        const welcome = m.value;
        conn.heartbeatTimeoutMs = welcome.heartbeatTimeout
          ? Number(welcome.heartbeatTimeout.seconds) * 1000 + welcome.heartbeatTimeout.nanos / 1e6
          : DEFAULT_HEARTBEAT_TIMEOUT_MS;
        this.welcome = welcome;
        this.failure = undefined;
        this.#debugLog = welcome.features.includes("debug_log");
        if (this.#debugLog) {
          diagLog("rt.fe.session.welcome", {
            session: welcome.sessionId,
            label: this.opts.label ?? "",
            connect_ms: Math.round(this.scheduler.now() - conn.openedAt),
            subscriptions: this.subs.size,
          });
        }
        conn.maxMessageBytes = welcome.limits?.maxClientMessageBytes || DEFAULT_MAX_MESSAGE_BYTES;
        this.maxMessageBytes = conn.maxMessageBytes;
        conn.live = true;
        this.watchHeartbeat(conn);
        this.setState("live");
        for (const sub of this.subs.values()) {
          sub.reset();
          if (!this.refuses(sub)) {
            conn.outbox.push(sub.open());
            sub.opened?.();
          }
        }
        return;
      }
      case "ping":
        conn.outbox.push(clientMessage({case: "pong", value: {pingSeq: msg.seq}}));
        return;
      case "viewStatus":
        this.subs.get(`${SubKind.VIEW}:${m.value.viewId}`)?.dispatch(m);
        return;
      case "windowState":
        this.subs.get(`${SubKind.VIEW}:${m.value.viewId}`)?.dispatch(m);
        return;
      case "objectState":
        this.subs.get(`${SubKind.OBJECT_WATCH}:${m.value.watchId}`)?.dispatch(m);
        return;
      case "objectEvents":
        this.subs.get(`${SubKind.OBJECT_STREAM}:${m.value.streamId}`)?.dispatch(m);
        return;
      case "panelState":
        this.subs.get(`${SubKind.PANEL}:${m.value.panelId}`)?.dispatch(m);
        return;
      case "topicsSubscribed":
      case "topicEvents":
      case "topicOverflow":
        this.subs.get(`${SubKind.TOPICS}:${m.value.subId}`)?.dispatch(m);
        return;
      case "keysPage":
      case "objectsPage":
      case "facets":
        this.requests.get(m.value.requestId)?.dispatch(m);
        return;
      case "subError":
        this.subError(m.value);
        return;
      default:
        return;
    }
  }

  private subError(error: SubError): void {
    if (error.kind === SubKind.REQUEST) {
      this.requests.get(error.id)?.fail(new SubscriptionError(error.code, error.message));
      return;
    }
    const key = `${error.kind}:${error.id}`;
    const sub = this.subs.get(key);
    this.subs.delete(key);
    sub?.fail(error);
  }

  private scheduleAck(conn: Connection): void {
    if (conn.ackScheduled) {
      return;
    }
    conn.ackScheduled = true;
    this.scheduler.frame(() => {
      conn.ackScheduled = false;
      if (this.conn !== conn || conn.applied <= conn.acked) {
        return;
      }
      conn.acked = conn.applied;
      conn.outbox.push(clientMessage({case: "ack", value: {appliedSeq: conn.applied}}));
    });
  }
}

export class ViewHandle implements Subscription {
  readonly kind = SubKind.VIEW;
  private rev = 1;
  private closed = false;

  constructor(
    private readonly client: RealtimeClient,
    readonly id: number,
    private query: ViewQueryInit,
    private window: WindowInit,
    private readonly handlers: ViewHandlers,
  ) {}

  get queryRev(): number {
    return this.rev;
  }

  /** Replaces the whole query; states for older revisions are dropped from here on. */
  update(query: ViewQueryInit, window?: WindowInit): void {
    if (this.closed) {
      return;
    }
    const msg = clientMessage({
      case: "updateView",
      value: {viewId: this.id, queryRev: this.rev + 1, query, window},
    });
    this.client.checkSize(msg);
    this.rev++;
    this.query = query;
    if (window) {
      this.window = window;
    } else {
      this.window = {...this.window, anchorUid: "", anchorIndex: 0};
    }
    this.client.send(msg);
  }

  setWindow(window: WindowInit): void {
    if (this.closed) {
      return;
    }
    this.window = window;
    this.client.send(clientMessage({case: "setWindow", value: {viewId: this.id, window}}));
  }

  /** Starts the full sweep that waits for demand (feature "load_details"); not replayed after a reconnect. */
  loadDetails(): void {
    if (this.closed) {
      return;
    }
    this.client.send(clientMessage({case: "loadDetails", value: {viewId: this.id}}));
  }

  close(): void {
    if (this.closed) {
      return;
    }
    this.closed = true;
    this.client.remove(this.kind, this.id);
    this.client.send(clientMessage({case: "closeView", value: {viewId: this.id}}));
    this.client.failViewRequests(this.id, new ConnectError("view closed", Code.Canceled));
  }

  open(): ClientMessage {
    return clientMessage({
      case: "openView",
      value: {viewId: this.id, query: this.query, window: this.window, queryRev: this.rev},
    });
  }

  reset(): void {
    safely(this.handlers.reset);
  }

  dispatch(msg: Msg): void {
    if (msg.case === "viewStatus" && msg.value.queryRev >= this.rev) {
      safely(this.handlers.status, msg.value);
    }
    if (msg.case === "windowState" && msg.value.queryRev >= this.rev) {
      safely(this.handlers.window, msg.value);
    }
  }

  fail(error: SubError): void {
    this.closed = true;
    this.client.failViewRequests(this.id, new SubscriptionError(error.code, error.message));
    safely(this.handlers.error, error);
  }
}

export class WatchHandle implements Subscription {
  readonly kind = SubKind.OBJECT_WATCH;
  private closed = false;

  constructor(
    private readonly client: RealtimeClient,
    readonly id: number,
    private readonly target: WatchObjectInit,
    private readonly handlers: WatchHandlers,
  ) {}

  close(): void {
    if (this.closed) {
      return;
    }
    this.closed = true;
    this.client.remove(this.kind, this.id);
    this.client.send(clientMessage({case: "unwatch", value: {watchId: this.id}}));
  }

  open(): ClientMessage {
    return clientMessage({case: "watchObject", value: {...this.target, watchId: this.id}});
  }

  reset(): void {
    safely(this.handlers.reset);
  }

  dispatch(msg: Msg): void {
    if (msg.case === "objectState") {
      safely(this.handlers.state, msg.value);
    }
  }

  fail(error: SubError): void {
    this.closed = true;
    safely(this.handlers.error, error);
  }
}

export class ObjectStreamHandle implements Subscription {
  readonly kind = SubKind.OBJECT_STREAM;
  private closed = false;

  constructor(
    private readonly client: RealtimeClient,
    readonly id: number,
    private readonly target: WatchObjectsInit,
    private readonly handlers: ObjectStreamHandlers,
  ) {}

  close(): void {
    if (this.closed) {
      return;
    }
    this.closed = true;
    this.client.remove(this.kind, this.id);
    this.client.send(clientMessage({case: "unwatchObjects", value: {streamId: this.id}}));
  }

  open(): ClientMessage {
    return clientMessage({case: "watchObjects", value: {...this.target, streamId: this.id}});
  }

  reset(): void {
    safely(this.handlers.reset);
  }

  dispatch(msg: Msg): void {
    if (msg.case === "objectEvents") {
      safely(this.handlers.events, msg.value);
    }
  }

  fail(error: SubError): void {
    this.closed = true;
    safely(this.handlers.error, error);
  }
}

export class TopicSubscription implements Subscription {
  readonly kind = SubKind.TOPICS;
  private closed = false;

  constructor(
    private readonly client: RealtimeClient,
    readonly id: number,
    private topics: string[],
    private readonly handlers: TopicHandlers,
  ) {}

  /** Replaces the topic set atomically, and clears an overflow. */
  setTopics(topics: string[]): void {
    if (this.closed) {
      return;
    }
    const msg = clientMessage({case: "subscribeTopics", value: {subId: this.id, topics}});
    this.client.checkSize(msg);
    this.topics = topics;
    this.client.send(msg);
  }

  close(): void {
    if (this.closed) {
      return;
    }
    this.closed = true;
    this.client.remove(this.kind, this.id);
    this.client.send(clientMessage({case: "unsubscribe", value: {subId: this.id}}));
  }

  open(): ClientMessage {
    return clientMessage({case: "subscribeTopics", value: {subId: this.id, topics: this.topics}});
  }

  reset(): void {}

  dispatch(msg: Msg): void {
    if (msg.case === "topicsSubscribed") {
      safely(this.handlers.subscribed);
    }
    if (msg.case === "topicEvents") {
      safely(this.handlers.events, msg.value);
    }
    if (msg.case === "topicOverflow") {
      safely(this.handlers.overflow);
      this.client.onFrame(() => this.setTopics(this.topics));
    }
  }

  fail(error: SubError): void {
    this.closed = true;
    safely(this.handlers.error, error);
  }
}

const MODEL_VERSION = /^model\/([1-9][0-9]*)\.(0|[1-9][0-9]*)$/;

/** The major of "model/<major>.<minor>"; undefined for anything else. */
export function modelMajor(version: string): number | undefined {
  const m = MODEL_VERSION.exec(version);
  return m ? Number(m[1]) : undefined;
}

interface SentValue {
  value: unknown;
  size: number;
}

/** What the forms of a panel may hold. The server takes 8 MiB, and counts a little more for each value. */
const MAX_PANEL_INPUT_BYTES = 7 << 20;

const encoder = new TextEncoder();

const sameValue = (a: unknown, b: unknown): boolean => a === b || (typeof a === "object" && JSON.stringify(a) === JSON.stringify(b));

export class PanelHandle implements Subscription {
  readonly kind = SubKind.PANEL;
  private closed = false;
  /** What the server has of each form, on this Session. */
  private readonly sent = new Map<string, {rev: number; values: Map<string, SentValue>}>();

  constructor(
    private readonly client: RealtimeClient,
    readonly id: number,
    private target: OpenPanelInit,
    private readonly handlers: PanelHandlers,
  ) {}

  /** Replaces the window's inputs; the next state is for them. A reconnect opens the panel with them. */
  setHost(host: PanelHostInit): void {
    if (this.closed) {
      return;
    }
    const msg = clientMessage({case: "updatePanelHost", value: {panelId: this.id, host}});
    this.client.checkSize(msg);
    this.target = {...this.target, host};
    this.client.send(msg);
  }

  /**
   * What the user has put into a form ("" for a dialog's own): all of it, of
   * which only what changed since the last update is sent. The answer is a model
   * whose form has rev as inputRev. Throws a RangeError when the values are more
   * than a panel may hold; then nothing of it was sent.
   */
  setInput(form: string, rev: number, values: Record<string, unknown>): void {
    if (this.closed || !this.client.supports("panel_input")) {
      return;
    }
    const was = this.sent.get(form)?.values;
    const now = new Map<string, SentValue>();
    const changed: string[] = [];
    for (const [id, value] of Object.entries(values)) {
      let v = was?.get(id);
      if (!v || !sameValue(v.value, value)) {
        const json = `${JSON.stringify(id)}:${JSON.stringify(value ?? null)}`;
        v = {value, size: encoder.encode(json).length};
        changed.push(json);
      }
      now.set(id, v);
    }
    const all = [now, ...[...this.sent].filter(([id]) => id !== form).map(([, f]) => f.values)];
    if (all.flatMap((f) => [...f.values()]).reduce((sum, v) => sum + v.size, 0) > MAX_PANEL_INPUT_BYTES) {
      throw new RangeError("the form's values are too large to be checked while typing");
    }
    this.sent.set(form, {rev, values: now});
    this.sendInput(form, rev, encoder.encode(`{${changed.join(",")}}`));
  }

  /** The form is not drawn any more: the server forgets its sensitive values. */
  closeInput(form: string): void {
    const was = this.sent.get(form);
    if (was) {
      this.sent.delete(form);
      this.sendInput(form, was.rev + 1, new Uint8Array());
    }
  }

  private sendInput(form: string, inputRev: number, values: Uint8Array): void {
    const part = this.client.maxPartBytes;
    for (let at = 0; at === 0 || at < values.length; at += part) {
      const value = {panelId: this.id, form, inputRev, valuesJson: values.subarray(at, at + part), more: at + part < values.length};
      this.client.send(clientMessage({case: "updatePanelInput", value}));
    }
  }

  close(): void {
    if (this.closed) {
      return;
    }
    this.closed = true;
    this.sent.clear();
    this.client.remove(this.kind, this.id);
    this.client.send(clientMessage({case: "closePanel", value: {panelId: this.id}}));
  }

  opened(): void {
    safely(this.handlers.opened);
  }

  open(): ClientMessage {
    return clientMessage({case: "openPanel", value: {...this.target, panelId: this.id}});
  }

  unsupported(features: readonly string[]): string | undefined {
    if (!features.includes("panels")) {
      return "This klados is too old to show plugin panels; update it";
    }
    const model = this.target.caps?.model ?? "";
    const major = modelMajor(model);
    if (major === undefined || !features.some((f) => modelMajor(f) === major)) {
      const produced = features.filter((f) => modelMajor(f) !== undefined).join(", ");
      return `This window draws ${model || "no model version"}; this klados produces ${produced || "none"}`;
    }
    return;
  }

  unavailable(reason: string): void {
    safely(this.handlers.unavailable, reason);
  }

  reset(): void {
    this.sent.clear();
    safely(this.handlers.reset);
  }

  dispatch(msg: Msg): void {
    if (msg.case === "panelState") {
      safely(this.handlers.state, msg.value);
    }
  }

  fail(error: SubError): void {
    this.closed = true;
    this.sent.clear();
    safely(this.handlers.error, error);
  }
}
