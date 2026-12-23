// Drop-in replacement for @wailsio/runtime, backed by the klados server:
// Events ride Connect server-streams from the event hub; Browser/System map
// to web APIs. Wired in via a Vite alias so app code and the generated
// models.js files keep their imports unchanged.

import { Code, ConnectError } from "@connectrpc/connect";
import { httpUrl } from "./base";
import { app, events, fromJsonBytes, toJsonBytes } from "./clients";

export interface WailsEvent {
	name: string;
	// Matches the original @wailsio/runtime typing: payloads are dynamic and
	// call sites narrow them in their callback signatures.
	// biome-ignore lint/suspicious/noExplicitAny: dynamic event payloads by design
	data: any;
}

// biome-ignore lint/suspicious/noExplicitAny: callbacks declare narrowed payload shapes
type EventCallback = (ev: any) => void;

/** The topic of the server's hub (AllTopics in internal/server/hub.go) that gets every event. */
const ALL_TOPICS = "*";
const RETRY_FIRST_MS = 500;
const RETRY_MAX_MS = 5000;
/** A stream without a batch for so long is gone: the server sends one every 15 s (aliveInterval in internal/server/hub.go). */
const QUIET_MS = 45_000;
const ANSWER_MS = 5000;

/** Whether the server answers a request, as a network that takes connections and passes nothing on does not. */
function answers(): Promise<boolean> {
	return fetch(httpUrl("/healthz"), { signal: AbortSignal.timeout(ANSWER_MS) }).then(
		() => true,
		() => false,
	);
}

/**
 * All Events.On subscriptions share ONE Connect server-stream. Browsers only
 * get HTTP/2 over TLS; on plain HTTP/1.1 each held-open stream eats one of
 * the ~6 connections per origin, so per-topic streams starve every other
 * request. It carries every topic: a stream of only those listened to had to
 * be replaced with every page, which lost what was said meanwhile.
 *
 * What is said while there is no stream is lost, too: "events:open" says when
 * there is one, and "events:missed" that it is not the first, for whoever has
 * to read the state again then.
 */
class EventMux {
	private topics = new Map<string, Set<EventCallback>>();
	private listening = false;

	on(name: string, cb: EventCallback): () => void {
		if (!this.listening) {
			this.listening = true;
			void this.listen();
		}
		let set = this.topics.get(name);
		if (!set) {
			set = new Set();
			this.topics.set(name, set);
		}
		set.add(cb);

		return () => {
			const callbacks = this.topics.get(name);
			if (!callbacks) return;
			callbacks.delete(cb);
			if (callbacks.size === 0) {
				this.topics.delete(name);
			}
		};
	}

	private say(name: string, data: () => unknown) {
		const callbacks = this.topics.get(name);
		if (!callbacks) return;
		const payload = { name, data: data() };
		for (const cb of [...callbacks]) {
			try {
				cb(payload);
			} catch (e) {
				// Of one listener: the others hear this and what follows.
				// biome-ignore lint/suspicious/noConsole: main.ts forwards console output to the server log
				console.error(`events: a listener of ${name} failed`, e);
			}
		}
	}

	private async listen() {
		let again = false;
		for (let backoff = RETRY_FIRST_MS; ; backoff = Math.min(backoff * 2, RETRY_MAX_MS)) {
			const stream = new AbortController();
			let quiet = setTimeout(() => stream.abort(), QUIET_MS);
			try {
				let open = false;
				for await (const batch of events.subscribe({ topics: [ALL_TOPICS] }, { signal: stream.signal })) {
					clearTimeout(quiet);
					quiet = setTimeout(() => stream.abort(), QUIET_MS);
					backoff = RETRY_FIRST_MS;
					if (!open) {
						// The server's first batch is empty and says that it listens.
						// Reading everything again takes all the browser's connections:
						// not before the server is known to answer.
						if (again && !(await answers())) break;
						open = true;
						this.say("events:open", () => null);
						if (again) this.say("events:missed", () => null);
						again = true;
					}
					for (const ev of batch.events) {
						this.say(ev.name, () => fromJsonBytes(ev.payloadJson));
					}
				}
			} catch {
				// transport error: fall through to backoff/retry
			}
			clearTimeout(quiet);
			stream.abort();
			await new Promise((r) => setTimeout(r, backoff));
		}
	}
}

const mux = new EventMux();

export const Events = {
	On(name: string, cb: EventCallback): () => void {
		return mux.on(name, cb);
	},
	Emit(name: string, data?: unknown): Promise<void> {
		return events
			.publish({ event: { name, payloadJson: toJsonBytes(data) } })
			.then(() => undefined);
	},
};

export const Browser = {
	// Desktop opens the system default browser via the AppService RPC (a Wails
	// webview's window.open would try to navigate inside the app, not launch
	// Safari/Chrome). Server mode returns Unimplemented, and we fall back to
	// window.open — correct for a real browser tab.
	async OpenURL(url: string): Promise<void> {
		try {
			await app.openURL({ url });
		} catch (err) {
			if (err instanceof ConnectError && err.code === Code.Unimplemented) {
				window.open(url, "_blank", "noopener,noreferrer");
				return;
			}
			throw err;
		}
	},
};

export const System = {
	IsMac(): boolean {
		const platform = navigator.platform ?? "";
		return /mac/i.test(platform) || /mac os/i.test(navigator.userAgent);
	},
};

// ---------------------------------------------------------------------------
// Compatibility surface for the generated bindings/models files.
// ---------------------------------------------------------------------------

export type CancellablePromise<T> = Promise<T>;

export const Call = {
	ByID(): never {
		throw new Error(
			"Wails Call.ByID is not available in the web build — the bindings facade should route through the Connect clients instead",
		);
	},
};

// $Create helpers mirror @wailsio/runtime's marshalling combinators used by
// the generated models.js files. Payloads are already plain JSON here, so
// they reduce to structural passthroughs.
type Creator<T = unknown> = (source: unknown) => T;

function identity<T>(source: unknown): T {
	return source as T;
}

export const Create = {
	Any: identity,
	Nullable<T>(creator: Creator<T>): Creator<T | null> {
		return (source) => (source === null || source === undefined ? null : creator(source));
	},
	Array<T>(creator: Creator<T>): Creator<T[]> {
		return (source) => (Array.isArray(source) ? source.map((it) => creator(it)) : []);
	},
	Map<V>(_keyCreator: Creator, valueCreator: Creator<V>): Creator<Record<string, V>> {
		return (source) => {
			if (source === null || typeof source !== "object") return {};
			const out: Record<string, V> = {};
			for (const [k, v] of Object.entries(source)) out[k] = valueCreator(v);
			return out;
		};
	},
	// Event payload hydrator used by some generated code — passthrough.
	Events: identity,
	Struct: identity,
};
