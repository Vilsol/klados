import type {LogsState} from "../pod-logs.svelte";

interface Said {
  puts?: {at: "end" | "start" | "time"; lines: {f?: number; t?: string; x: string}[]}[];
  sources?: {from: number; held: Record<string, unknown>}[];
  state?: LogsState;
}

/** The server's end of what a panel has over a websocket, played by hand. */
export class LogsSocket {
  static readonly OPEN = 1;
  static all: LogsSocket[] = [];
  static get last(): LogsSocket {
    return LogsSocket.all[LogsSocket.all.length - 1];
  }

  readyState = 0;
  sent: Record<string, unknown>[] = [];
  onopen?: () => void;
  onmessage?: (e: {data: string}) => void;
  onclose?: (e?: {code: number}) => void;

  constructor(readonly url: string) {
    LogsSocket.all.push(this);
    queueMicrotask(() => {
      if (this.readyState === 0) {
        this.readyState = LogsSocket.OPEN;
        this.onopen?.();
      }
    });
  }

  send(data: string) {
    this.sent.push(JSON.parse(data));
  }

  close() {
    this.readyState = 3;
  }

  say(message: object) {
    this.onmessage?.({data: JSON.stringify(message)});
  }

  /** As a connection that breaks. */
  drop() {
    this.readyState = 3;
    this.onclose?.();
  }
}

/** What a server says first of a container that has written this. */
export const written = (container: string, ...texts: string[]): Said => ({
  sources: [{from: 1, held: {pod: "web-1", container, lines: texts.length}}],
  puts: [{at: "end", lines: texts.map((x, i) => ({f: 1, t: `2026-01-01T00:00:0${i}.000000000Z`, x}))}],
  state: {},
});
