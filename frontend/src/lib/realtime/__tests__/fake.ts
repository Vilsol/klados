import {create, type MessageInitShape} from "@bufbuild/protobuf";
import {Code, ConnectError, createRouterTransport, type Transport} from "@connectrpc/connect";
import {type ClientMessage, RealtimeService, type ServerMessage, ServerMessageSchema} from "../../../gen/klados/v1/realtime_pb";
import type {Scheduler} from "../client";

type ServerMsg = MessageInitShape<typeof ServerMessageSchema>["msg"];
type ClientCase = NonNullable<ClientMessage["msg"]["case"]>;
type ClientValues = {[K in ClientCase]: Extract<ClientMessage["msg"], {case: K}>["value"]};

/** Yields to the event loop so in-memory streams make progress. */
export function tick(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

/** One Session as the scripted server sees it. */
export class FakeSession {
  readonly received: ClientMessage[] = [];
  private seq = 0n;
  private readonly out: ServerMessage[] = [];
  private wakeOut: (() => void) | undefined;
  private ended: ConnectError | null | undefined;
  private readonly waiters: (() => void)[] = [];

  constructor(requests: AsyncIterable<ClientMessage>) {
    void (async () => {
      try {
        for await (const msg of requests) {
          this.received.push(msg);
          for (const w of this.waiters.splice(0)) {
            w();
          }
        }
      } catch {
        // the client went away
      }
    })();
  }

  send(msg: ServerMsg, seq?: bigint): void {
    this.seq = seq ?? this.seq + 1n;
    this.out.push(create(ServerMessageSchema, {seq: this.seq, msg}));
    this.wakeOut?.();
  }

  welcome(heartbeatTimeoutSeconds = 45, features: string[] = []): void {
    this.send({
      case: "welcome",
      value: {
        features,
        sessionId: "s",
        protocolVersion: 1,
        creditBytes: 1n << 20n,
        heartbeatTimeout: {seconds: BigInt(heartbeatTimeoutSeconds)},
        limits: {maxClientMessageBytes: 1 << 20},
      },
    });
  }

  /** Ends the Session, with an error unless err is null. */
  end(err: ConnectError | null = new ConnectError("dropped", Code.Unavailable)): void {
    this.ended = err;
    this.wakeOut?.();
  }

  of<C extends ClientCase>(kind: C): ClientValues[C][] {
    const out: ClientValues[C][] = [];
    for (const msg of this.received) {
      if (msg.msg.case === kind) {
        out.push(msg.msg.value as ClientValues[C]);
      }
    }
    return out;
  }

  async waitFor(kind: ClientCase, count = 1): Promise<void> {
    for (let i = 0; i < 200 && this.of(kind).length < count; i++) {
      await new Promise<void>((resolve) => {
        this.waiters.push(resolve);
        setTimeout(resolve, 5);
      });
    }
    if (this.of(kind).length < count) {
      throw new Error(`no ${kind} from the client`);
    }
  }

  async *responses(): AsyncIterable<ServerMessage> {
    for (;;) {
      const next = this.out.shift();
      if (next) {
        yield next;
        continue;
      }
      if (this.ended !== undefined) {
        if (this.ended) {
          throw this.ended;
        }
        return;
      }
      await new Promise<void>((resolve) => {
        this.wakeOut = resolve;
      });
      this.wakeOut = undefined;
    }
  }
}

export class FakeServer {
  readonly sessions: FakeSession[] = [];
  readonly transport: Transport = createRouterTransport(({service}) => {
    service(RealtimeService, {
      session: (requests) => {
        const session = new FakeSession(requests);
        this.sessions.push(session);
        return session.responses();
      },
    });
  });

  async session(n: number): Promise<FakeSession> {
    for (let i = 0; i < 200 && this.sessions.length <= n; i++) {
      await tick();
    }
    const s = this.sessions[n];
    if (!s) {
      throw new Error(`session ${n} never opened`);
    }
    return s;
  }
}

/** Manual clock and animation frames. */
export class FakeScheduler implements Scheduler {
  private t = 0;
  private readonly frames: (() => void)[] = [];
  private timers: {at: number; cb: () => void}[] = [];

  frame(cb: () => void): void {
    this.frames.push(cb);
  }

  runFrames(): void {
    for (const cb of this.frames.splice(0)) {
      cb();
    }
  }

  setTimeout(cb: () => void, ms: number): () => void {
    const timer = {at: this.t + ms, cb};
    this.timers.push(timer);
    return () => {
      this.timers = this.timers.filter((t) => t !== timer);
    };
  }

  now(): number {
    return this.t;
  }

  async advance(ms: number): Promise<void> {
    const target = this.t + ms;
    for (;;) {
      this.timers.sort((a, b) => a.at - b.at);
      const next = this.timers[0];
      if (!next || next.at > target) {
        break;
      }
      this.timers.shift();
      this.t = next.at;
      next.cb();
      await tick();
    }
    this.t = target;
    await tick();
  }
}
