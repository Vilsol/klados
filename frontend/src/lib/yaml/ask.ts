import {log} from "$lib/caught";
import {wsUrl} from "$lib/transport/base";
import {openLink} from "$lib/utils/links";

/** What an editor asks: what is wrong with text; or what can stand, or what the field is, where rest begins. */
export interface Question {
  type: "lint" | "complete" | "hover";
  text: string;
  rest?: string;
}

/** schema.Answer of internal/ui/editor/schema. */
export interface Answer {
  marks?: Mark[];
  /** The word there, which an offer replaces. */
  before?: string;
  after?: string;
  offers?: Offer[];
  says?: string;
}

export interface Mark {
  /** From 1. */
  line: number;
  from: number;
  to: number;
  text: string;
  warning?: boolean;
}

export interface Offer {
  label: string;
  insert: string;
  detail?: string;
  doc?: string;
  required?: boolean;
}

/** Who knows what an editor asks. */
export interface YamlHelper {
  ask: (q: Question) => Promise<Answer | undefined>;
  /** Runs when there is something else to say of the text that was linted last. */
  news?: () => void;
  open?: (url: string) => void;
  close?: () => void;
}

/** What a text is: textRequest of internal/server/text.go. */
export type TextRequest =
  | {of: "objects"; context: string; namespace: string; create: boolean; gvr?: string}
  | {of: "object"; context: string; gvr: string; kind: string}
  | {of: "value"; context: string; gvr: string}
  | {of: "value"; schema: Record<string, unknown>};

/** Of a longer text there is no help: all of it is sent with each question. */
const LONG = 1 << 20;
/** How long a place waits for what the cluster is still to say. */
const PATIENCE = 3000;

interface Asked {
  seq: number;
  q: Question;
  answer?: Answer;
  done?: (answer?: Answer) => void;
}

/**
 * klados' server (/ws/yaml), which has the help of the native client's editor. The text goes where saving it
 * does, and the server keeps none of it. The connection begins with the first question.
 */
export class YamlSocket implements YamlHelper {
  news?: () => void;
  readonly open = openLink;
  readonly #of: TextRequest;
  #socket: WebSocket | undefined;
  #seq = 0;
  /** The last question of each. */
  #lint: Asked | undefined;
  #place: Asked | undefined;

  constructor(of: TextRequest) {
    this.#of = of;
  }

  ask(q: Question): Promise<Answer | undefined> {
    const lint = q.type === "lint";
    const last = lint ? this.#lint : this.#place;
    if (lint && last?.answer && last.q.text === q.text) {
      return Promise.resolve(last.answer);
    }
    last?.done?.();
    const none = (lint && !q.text.trim()) || q.text.length + (q.rest?.length ?? 0) > LONG;
    const asked: Asked | undefined = none ? undefined : {seq: ++this.#seq, q};
    if (lint) {
      this.#lint = asked;
    } else {
      this.#place = asked;
    }
    return new Promise((resolve) => {
      if (!asked) {
        resolve(undefined);
        return;
      }
      asked.done = resolve;
      if (!lint) {
        setTimeout(resolve, PATIENCE);
      }
      this.#say(asked);
    });
  }

  close() {
    const socket = this.#socket;
    this.#socket = undefined;
    socket?.close();
    this.#lint?.done?.();
    this.#place?.done?.();
    this.#lint = this.#place = undefined;
  }

  #say({seq, q}: Asked) {
    const socket = this.#socket ?? this.#dial();
    if (socket.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({...q, seq}));
    }
  }

  #dial(): WebSocket {
    const socket = new WebSocket(wsUrl("/ws/yaml"));
    this.#socket = socket;
    socket.onopen = () => {
      socket.send(JSON.stringify(this.#of));
      for (const asked of [this.#lint, this.#place]) {
        if (asked?.done) {
          this.#say(asked);
        }
      }
    };
    socket.onmessage = (e) => {
      socket.send('{"type":"taken"}');
      let got: Answer & {seq: number};
      try {
        got = JSON.parse(e.data);
      } catch (err) {
        void log("reading the help with a text", err);
        this.close(); // the next question has a new connection
        return;
      }
      const {seq, ...answer} = got;
      const asked = [this.#lint, this.#place].find((a) => a?.seq === seq);
      if (this.#socket !== socket || !asked) {
        return;
      }
      asked.answer = answer;
      if (asked.done) {
        asked.done(answer);
        asked.done = undefined;
      } else {
        this.news?.();
      }
    };
    // Also of a connection that failed. The next question has a new one.
    socket.onclose = () => {
      if (this.#socket === socket) {
        this.close();
      }
    };
    return socket;
  }
}
