import {MAX_LOG_LINES, putLines, type LogLine, type LogPlace} from "@klados/ui";
import {Events} from "@wailsio/runtime";
import {keeping} from "$lib/caught";
import {wsUrl} from "$lib/transport/base";

/** Whose logs, and what of them: internal/server/podlogs.go, logsRequest. */
export interface LogsRequest {
  context: string;
  namespace: string;
  /** Of a pod or a workload; without a name, labels select the pods. */
  gvr?: string;
  name?: string;
  labels?: Record<string, string>;
  /** "" for all. */
  container: string;
  previous?: boolean;
  /** How many lines are read at first. */
  lines?: number;
  /** What is written after those is not read. */
  once?: boolean;
}

/** What there is to say about the logs (logsState). */
export interface LogsState {
  tone?: "warn" | "bad";
  text?: string;
  retry?: boolean;
  ended?: boolean;
  older?: boolean;
  loads?: number;
  olderError?: string;
  pods?: string;
}

export interface LogsSource {
  pod: string;
  container: string;
  /** Which of the pods it is, in the order they came. */
  index: number;
}

interface Frame {
  puts?: {at: LogPlace; lines: {f?: number; t?: string; x: string}[]}[];
  sources?: {from: number; held: {pod: string; container: string}}[];
  state?: LogsState;
}

/** So long a message is looked at before the next one is asked for: what comes meanwhile is in that. */
const TAKE_MS = 50;
const RETRY_MS = 1000;
const RETRY_MAX_MS = 10_000;

/**
 * The logs that a panel shows, until close. The server finds the pods, follows them and goes on after
 * whatever ended them; here are the lines. When the connection breaks, the next one says what
 * is here already, in the server's own words, and goes on from there.
 */
export class PodLogs {
  lines = $state.raw<LogLine[]>([]);
  /** How many lines are gone, as there was no room. */
  dropped = $state(0);
  state = $state.raw<LogsState>({});
  /** The first message has come. */
  known = $state(false);
  /** There is no connection now; another try follows. */
  lost = $state(false);
  /** Older lines that were asked for have not come yet. */
  loading = $derived.by(() => this.#wanted > (this.state.loads ?? 0));

  #wanted = $state(0);
  readonly #request: LogsRequest;
  #socket?: WebSocket;
  #timer?: ReturnType<typeof setTimeout>;
  #wait = RETRY_MS;
  readonly #sources = new Map<string, LogsSource>();
  readonly #held = new Map<string, unknown>();
  readonly #offMissed: () => void;

  constructor(request: LogsRequest) {
    this.#request = request;
    this.#dial();
    // After a sleep a dead connection may look open for minutes; the event stream has found out.
    this.#offMissed = Events.On("events:missed", () => this.#dial());
  }

  /** Reads lines before the first one, some or all. */
  older(all = false) {
    if (this.state.older && !this.loading && this.#send({type: "older", all})) {
      this.#wanted++;
    }
  }

  retry() {
    this.#send({type: "retry"});
  }

  close() {
    this.#offMissed();
    clearTimeout(this.#timer);
    const socket = this.#socket;
    this.#socket = undefined;
    socket?.close();
  }

  #send(message: unknown): boolean {
    if (this.#socket?.readyState !== WebSocket.OPEN) {
      return false;
    }
    this.#socket.send(JSON.stringify(message));
    return true;
  }

  #dial() {
    clearTimeout(this.#timer);
    this.#socket?.close();
    const socket = new WebSocket(wsUrl("/ws/podlogs"));
    this.#socket = socket;
    this.#wanted = 0;
    this.state = {...this.state, loads: 0};
    const sources = new Map<number, LogsSource>();
    socket.onopen = () => {
      if (this.#socket !== socket) {
        return;
      }
      const first = this.lines[0]?.time || undefined;
      this.#send({...this.#request, keep: MAX_LOG_LINES, count: this.lines.length, first, dropped: this.dropped > 0, held: [...this.#held.values()]});
    };
    socket.onmessage = (e) => {
      if (this.#socket !== socket) {
        return;
      }
      this.known = true;
      this.lost = false;
      this.#wait = RETRY_MS;
      keeping("reading what came of a log", () => this.#take(JSON.parse(e.data), sources));
      setTimeout(() => this.#socket === socket && this.#send({type: "taken"}), TAKE_MS);
    };
    // Also of a connection that failed: a close follows every error.
    socket.onclose = () => {
      if (this.#socket !== socket) {
        return;
      }
      this.lost = true;
      this.#timer = setTimeout(() => this.#dial(), this.#wait);
      this.#wait = Math.min(this.#wait * 2, RETRY_MAX_MS);
    };
  }

  #take(frame: Frame, sources: Map<number, LogsSource>) {
    for (const {from, held} of frame.sources ?? []) {
      const key = `${held.pod}/${held.container}`;
      this.#held.set(key, held);
      let source = this.#sources.get(key);
      if (!source) {
        const others = [...this.#sources.values()];
        const index = others.find((s) => s.pod === held.pod)?.index ?? new Set(others.map((s) => s.pod)).size;
        source = {pod: held.pod, container: held.container, index};
        this.#sources.set(key, source);
      }
      sources.set(from, source);
    }
    let {lines, dropped} = {lines: this.lines, dropped: this.dropped};
    for (const put of frame.puts ?? []) {
      const more = put.lines.map((l) => ({text: l.x, time: l.t ?? "", source: sources.get(l.f ?? 0), note: !l.f}));
      const after = putLines(lines, put.at, more, MAX_LOG_LINES, dropped > 0);
      lines = after.lines;
      dropped += after.dropped;
    }
    this.lines = lines;
    this.dropped = dropped;
    if (frame.state) {
      this.state = frame.state;
    }
  }
}
