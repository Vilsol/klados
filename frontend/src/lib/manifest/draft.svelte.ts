import {log} from "$lib/caught";
import {Events} from "@wailsio/runtime";
import {wsUrl} from "$lib/transport/base";

export interface DraftRequest {
  context: string;
  /** Where the objects go that say no namespace. */
  namespace: string;
  text: string;
  /** Create the objects, and do not apply them. */
  create: boolean;
}

/** What there is to say of the objects together: internal/server/manifest.go, draftPage. */
export interface DraftPage {
  stage: "writing" | "trying" | "asking" | "sending" | "done";
  /** Why the check came to no end, in the stage "writing". */
  trouble?: string;
  title: string;
  summary: string;
  /** The button that sends them, and why it is off. */
  send?: string;
  off?: string;
  why?: string;
  others?: string;
  untried?: string;
  filled?: string;
  /** All of the text was sent and taken. */
  complete?: boolean;
}

/** What the user can say of the fields that others manage. */
export interface DraftAnswer {
  choice: number;
  label: string;
  then: string;
  chosen?: boolean;
  off?: string;
}

export interface DraftItem {
  id: number;
  title: string;
  says: string;
  sign: string;
  tone?: "ok" | "info" | "warn" | "bad";
  line: number;
  asked?: boolean;
  answers?: DraftAnswer[];
}

export interface DraftField {
  field: string;
  manager: string;
  /** The value as it is and as it would be, as JSON; none if it is not set. */
  from?: string;
  to?: string;
  /** Why they are not shown. */
  why?: string;
}

export interface DraftShown {
  id: number;
  diff?: string;
  says?: string;
  fields?: DraftField[];
  /** What is shown is without the values of a Secret, or, if shown, has them. */
  values?: {shown?: boolean; says: string};
}

/** The one object that was created, to be opened. */
export interface DraftMade {
  gvr: string;
  namespace: string;
  name: string;
  says: string;
}

interface Frame {
  seq: number;
  /** How many choices the rest goes by. */
  choices?: number;
  page?: DraftPage;
  order?: number[];
  items?: DraftItem[];
  shown?: DraftShown;
  all?: DraftAnswer[] | null;
  made?: DraftMade;
}

const TOO_LARGE = 1009;

/**
 * What becomes of a text with objects: checked first, then sent once the user said so. The rules are
 * the server's, which are those of the native client too (internal/ui/manifest); here is what it said.
 * It lasts for one connection, and when that ends no more is sent than what is on its way.
 */
export class ManifestDraft {
  page = $state.raw<DraftPage>({stage: "trying", title: "", summary: ""});
  /** In the order in which they are shown. */
  items = $state.raw<DraftItem[]>([]);
  all = $state.raw<DraftAnswer[]>([]);
  shown = $state.raw<DraftShown | undefined>();
  made = $state.raw<DraftMade | undefined>();
  /** The id of the item to show. */
  at = $state(0);
  /** The connection broke, and it is not known what became of the objects. */
  lost = $state(false);

  readonly #socket: WebSocket;
  readonly #offMissed: () => void;
  readonly #byId = new Map<number, DraftItem>();
  #order: number[] = [];
  #seq = 0;
  #chosen = $state(0);
  #heard = $state(0);
  #sent = false;
  #closed = false;

  constructor(request: DraftRequest) {
    this.#socket = new WebSocket(wsUrl("/ws/manifest"));
    this.#socket.onopen = () => this.#say(request);
    this.#socket.onmessage = (e) => {
      if (this.#closed) {
        return;
      }
      try {
        this.#take(JSON.parse(e.data));
      } catch (err) {
        // The page would not show any more what is sent.
        void log("reading what becomes of a manifest", err);
        this.#broke();
        return;
      }
      this.#say({type: "taken"});
    };
    // Also of a connection that failed: a close follows every error.
    this.#socket.onclose = (e) => this.#broke(e?.code);
    // After a sleep a dead connection may look open for minutes; the event stream has found out.
    this.#offMissed = Events.On("events:missed", () => this.#broke());
  }

  /** The last choice is not in what the page shows yet, so nothing can be sent. */
  get choosing() {
    return this.#heard < this.#chosen;
  }

  show(id: number) {
    this.at = id;
    this.#say({type: "show", id});
  }

  /** Asks for the values of one Secret, or has them hidden again. Until then the server has not sent them. */
  reveal(id: number, on: boolean) {
    this.#say({type: "values", id, on});
  }

  choose(choice: number, ids: number[]) {
    this.#chosen++;
    this.#say({type: "choose", choice, ids});
  }

  /** Sends what the page shows; if that is not what the server has now, it shows that instead. */
  send() {
    this.#sent = true;
    this.#say({type: "send", seq: this.#seq});
  }

  stop() {
    this.#say({type: "stop"});
  }

  close() {
    this.#closed = true;
    this.#offMissed();
    this.#socket.close();
  }

  #say(message: unknown) {
    if (this.#socket.readyState === WebSocket.OPEN) {
      this.#socket.send(JSON.stringify(message));
    }
  }

  #broke(code?: number) {
    if (this.#closed) {
      return;
    }
    this.close();
    if (this.shown?.values?.shown) {
      this.shown = undefined; // nobody could hide them any more
    }
    if (this.#sent) {
      this.lost = this.page.stage !== "done";
    } else {
      const why = code === TOO_LARGE ? "The text is too large." : "The connection to klados broke.";
      this.page = {...this.page, stage: "writing", trouble: `${why} Nothing was sent.`};
    }
  }

  #take(frame: Frame) {
    const {stage} = this.page;
    const empty = this.items.length === 0;
    this.#seq = frame.seq;
    this.#heard = frame.choices ?? this.#heard;
    this.page = frame.page ?? this.page;
    this.shown = frame.shown ?? this.shown;
    this.made = frame.made ?? this.made;
    this.all = frame.all === undefined ? this.all : (frame.all ?? []);
    if (frame.items || frame.order) {
      this.#order = frame.order ?? this.#order;
      for (const item of frame.items ?? []) {
        this.#byId.set(item.id, item);
      }
      this.items = this.#order.flatMap((id) => this.#byId.get(id) ?? []);
    }
    if (this.items.length > 0 && (empty || stage !== this.page.stage)) {
      this.show((this.items.find((i) => i.asked) ?? this.items[0]).id);
    }
  }
}
