import {wsUrl} from "$lib/transport/base";
import type {DraftRequest} from "./draft.svelte";

export interface Mark {
  /** From 1; 0 if it is about the whole text. */
  line: number;
  text: string;
}

/** Of a longer text only a check says what is wrong with it: all of it is sent after each pause in the typing. */
const LONG = 1 << 20;

/**
 * What is wrong with a text while it is written, as the server finds it (/ws/manifest, internal/ui/manifest):
 * its syntax, a kind or a namespace that the cluster does not have, the same object twice. The text goes
 * where a check sends it, and the server forgets it with the connection, which begins with the first text.
 */
export class ManifestChecks {
  readonly #of: Omit<DraftRequest, "text">;
  readonly #changed: () => void;
  #socket: WebSocket | undefined;
  #text = "";
  #seq = 0;
  /** Of the text, undefined while nobody has looked at it. */
  #marks: Mark[] | undefined = [];
  #answer: ((marks: Mark[]) => void) | undefined;

  /** changed runs when there is something else to say of the same text, as the server knows more of the cluster. */
  constructor(of: Omit<DraftRequest, "text">, changed: () => void) {
    this.#of = of;
    this.#changed = changed;
  }

  find(text: string): Mark[] | Promise<Mark[]> {
    if (text === this.#text && this.#marks) {
      return this.#marks;
    }
    this.#answer?.([]);
    this.#answer = undefined;
    this.#text = text;
    this.#seq++;
    this.#marks = text.trim() && text.length <= LONG ? undefined : [];
    return (
      this.#marks ??
      new Promise((resolve) => {
        this.#answer = resolve;
        this.#ask();
      })
    );
  }

  close() {
    const socket = this.#socket;
    this.#socket = undefined;
    socket?.close();
    this.#answer?.([]);
    this.#answer = undefined;
  }

  #ask() {
    const socket = this.#socket ?? this.#dial();
    if (socket.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({type: "text", seq: this.#seq, text: this.#text}));
    }
  }

  #dial(): WebSocket {
    const socket = new WebSocket(wsUrl("/ws/manifest"));
    this.#socket = socket;
    socket.onopen = () => {
      socket.send(JSON.stringify({...this.#of, checks: true}));
      if (!this.#marks) {
        this.#ask();
      }
    };
    socket.onmessage = (e) => {
      socket.send('{"type":"taken"}');
      const {marks: found} = JSON.parse(e.data) as {marks?: {seq: number; marks: Mark[]}};
      if (this.#socket !== socket || found?.seq !== this.#seq) {
        return;
      }
      this.#marks = found.marks;
      if (this.#answer) {
        this.#answer(found.marks);
        this.#answer = undefined;
      } else {
        this.#changed();
      }
    };
    // Also of a connection that failed. The next text has a new one.
    socket.onclose = () => {
      if (this.#socket === socket) {
        this.close();
      }
    };
    return socket;
  }
}
