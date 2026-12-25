import {fromBinary} from "@bufbuild/protobuf";
import {Events} from "@wailsio/runtime";
import {type EventsAnswer, EventsFrameSchema} from "../../gen/klados/v1/eventspage_pb";
import type {ConnectionState, ViewHandlers, ViewQueryInit, WindowInit} from "$lib/realtime/client";
import type {RowsClient, RowsHandle} from "$lib/realtime/view-store.svelte";
import {keeping} from "$lib/caught";
import {wsUrl} from "$lib/transport/base";

/** What to see of the events: internal/server/events.go, eventsFilter. */
export interface EventsFilter {
  hideWarnings: boolean;
  hideNormal: boolean;
  /** Of the objects that the events are about; none is all. */
  kinds: string[];
  reasons: string[];
  text: string;
  /** One row for the events of a reason about an object. */
  grouped: boolean;
  /** Unix times in milliseconds, 0 for all of the time. */
  from: number;
  to: number;
}

export const ALL_EVENTS: EventsFilter = {hideWarnings: false, hideNormal: false, kinds: [], reasons: [], text: "", grouped: false, from: 0, to: 0};

/** Whether the filter hides anything. */
export function narrows(f: EventsFilter): boolean {
  return f.hideWarnings || f.hideNormal || f.kinds.length > 0 || f.reasons.length > 0 || f.text.trim() !== "" || f.to > f.from;
}

type Query = ViewQueryInit & {events?: EventsFilter};

const RETRY_MS = 1000;
const RETRY_MAX_MS = 10_000;
const none = () => Promise.reject(new Error("the page of the events has rows only"));

/**
 * The events of a cluster as the server filters, groups and counts them, over /ws/events: the rows in
 * view for a ViewStore, and the answer for what is around them. The rules are those of the native
 * client (internal/ui/events). A page that nobody sees costs the server nothing.
 */
export class EventStream implements RowsClient {
  answer = $state.raw<EventsAnswer | undefined>();
  state: ConnectionState = "connecting";
  readonly limits = undefined;
  readonly debugLog = false;
  readonly sessionId = "";

  readonly #listeners = new Set<(state: ConnectionState) => void>();
  #socket?: WebSocket;
  #timer?: ReturnType<typeof setTimeout>;
  #wait = RETRY_MS;
  #handlers?: ViewHandlers;
  #query: Query = {};
  #window: WindowInit = {};
  #rev = 1;
  #labels = 1;
  /** The minutes that the server knows this clock to be ahead of UTC. */
  #zone = 0;
  readonly #offMissed: () => void;
  readonly #onVisible = () => this.#send({shown: !document.hidden});

  constructor() {
    // After a sleep a dead connection may look open for minutes; the event stream has found out.
    this.#offMissed = Events.On("events:missed", () => this.#handlers && this.#dial());
    document.addEventListener("visibilitychange", this.#onVisible);
  }

  close() {
    this.#offMissed();
    document.removeEventListener("visibilitychange", this.#onVisible);
    this.#hangUp();
  }

  /** How many times have room below the timeline. */
  set labels(n: number) {
    if (n !== this.#labels) {
      this.#labels = n;
      this.#send({labels: n});
    }
  }

  onState(listener: (state: ConnectionState) => void) {
    this.#listeners.add(listener);
    return () => this.#listeners.delete(listener);
  }

  hasFeature() {
    return false;
  }

  /** There is one view; a second one takes its place. */
  openView(query: Query, window: WindowInit, handlers: ViewHandlers): RowsHandle {
    [this.#query, this.#window, this.#handlers] = [query, window, handlers];
    this.#dial();
    const rev = () => this.#rev;
    return {
      id: 1,
      get queryRev() {
        return rev();
      },
      update: (next: Query, to?: WindowInit) => {
        this.#rev++;
        this.#query = next;
        this.#window = to ?? {...this.#window, anchorUid: "", anchorIndex: 0};
        this.#send({query: this.#asked(), window: this.#window});
      },
      setWindow: (to: WindowInit) => {
        this.#window = to;
        this.#send({window: to});
      },
      loadDetails: () => undefined,
      close: () => this.#hangUp(),
    };
  }

  resolveKeys = none;
  fetchObjects = none;
  getFacets = none;

  #asked() {
    const {context, namespaces, sort, columnIds, events} = this.#query;
    return {rev: this.#rev, context, namespaces, sort: sort?.columnId, descending: sort?.descending, columns: columnIds, filter: events ?? ALL_EVENTS};
  }

  #send(message: object) {
    if (this.#socket?.readyState === WebSocket.OPEN) {
      this.#socket.send(JSON.stringify({type: "events", ...message}));
    }
  }

  #hangUp() {
    clearTimeout(this.#timer);
    this.#handlers = undefined;
    const socket = this.#socket;
    this.#socket = undefined;
    socket?.close();
  }

  #becomes(state: ConnectionState) {
    this.state = state;
    for (const listener of this.#listeners) {
      listener(state);
    }
  }

  #dial() {
    clearTimeout(this.#timer);
    this.#socket?.close();
    const socket = new WebSocket(wsUrl("/ws/events"));
    socket.binaryType = "arraybuffer";
    this.#socket = socket;
    socket.onopen = () => {
      if (this.#socket !== socket) {
        return;
      }
      this.#handlers?.reset?.();
      this.#zone = -new Date().getTimezoneOffset();
      this.#send({query: this.#asked(), window: this.#window, labels: this.#labels, shown: !document.hidden, zone: this.#zone});
      this.#becomes("live");
    };
    socket.onmessage = (e) => {
      if (this.#socket !== socket) {
        return;
      }
      this.#wait = RETRY_MS;
      keeping("reading what came of the events", () => {
        const frame = fromBinary(EventsFrameSchema, new Uint8Array(e.data));
        this.answer = frame.answer ?? this.answer;
        // Not the rows of the query before, which were on their way: their anchor would move the list off its top.
        if (frame.window?.queryRev === this.#rev) {
          this.#handlers?.window?.(frame.window);
        }
        if (frame.status?.queryRev === this.#rev) {
          this.#handlers?.status?.(frame.status);
        }
      });
      socket.send('{"type":"taken"}');
      const zone = -new Date().getTimezoneOffset();
      if (zone !== this.#zone) {
        this.#zone = zone;
        this.#send({zone});
      }
    };
    // Also of a connection that failed: a close follows every error.
    socket.onclose = () => {
      if (this.#socket !== socket) {
        return;
      }
      this.#timer = setTimeout(() => this.#dial(), this.#wait);
      this.#wait = Math.min(this.#wait * 2, RETRY_MAX_MS);
      this.#becomes("reconnecting");
    };
  }
}
