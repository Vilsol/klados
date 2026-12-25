import "./lib/utils/leave-guard";
import "./lib/utils/webkit-keys";
import {mount} from "svelte";
import App from "./App.svelte";
import "@fontsource/jetbrains-mono";
import "./app.css";
import {followPlugins} from "$lib/plugins/slots.svelte.js";
import {streamingStore} from "$lib/stores/streaming.svelte.js";

// What the page writes on its console goes to the log of klados, too. What is
// written before the address of klados is known waits.
const queue: [string, string][] = [];

function send(level: string, args: unknown[]) {
  queue.push([level, args.map(text).join(" ")]);
  if (!streamingStore.config) {
    return;
  }
  for (const [l, body] of queue.splice(0)) {
    fetch(`${streamingStore.logSinkUrl()}?level=${l}`, {method: "POST", body}).catch(() => {
      /* empty */
    });
  }
}

// A console call never throws, whatever it is given (a DOM node, a store).
function text(a: unknown): string {
  try {
    if (a instanceof Error) {
      return a.stack?.includes(a.message) ? a.stack : `${a}\n${a.stack ?? ""}`;
    }
    return typeof a === "object" ? JSON.stringify(a) : String(a);
  } catch {
    return Object.prototype.toString.call(a);
  }
}

for (const [name, level] of [["log", "info"], ["warn", "warn"], ["error", "error"], ["debug", "debug"]] as const) {
  const own = console[name].bind(console);
  console[name] = (...args: unknown[]) => {
    own(...args);
    send(level, args);
  };
}

// Disable native text-assist globally — macOS WebView otherwise tries to
// autocomplete/autocorrect every input, which breaks comboboxes and k8s name
// fields. No login or address forms in this app, so blanket disable is safe.
function disableAssist(el: Element) {
  if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) {
    if (!el.hasAttribute("autocomplete")) el.setAttribute("autocomplete", "off");
    if (!el.hasAttribute("autocorrect")) el.setAttribute("autocorrect", "off");
    if (!el.hasAttribute("autocapitalize")) el.setAttribute("autocapitalize", "off");
    if (!el.hasAttribute("spellcheck")) el.setAttribute("spellcheck", "false");
  } else if (el instanceof HTMLElement && el.isContentEditable && !el.hasAttribute("spellcheck")) {
    el.setAttribute("spellcheck", "false");
  }
}

function scan(root: ParentNode) {
  if (root instanceof Element) disableAssist(root);
  for (const el of root.querySelectorAll("input, textarea, [contenteditable='true'], [contenteditable='']")) {
    disableAssist(el);
  }
}

scan(document);
new MutationObserver((mutations) => {
  for (const m of mutations) {
    for (const node of m.addedNodes) {
      if (node.nodeType === 1) scan(node as Element);
    }
    if (m.type === "attributes" && m.target instanceof Element) {
      disableAssist(m.target);
    }
  }
}).observe(document.documentElement, {
  childList: true,
  subtree: true,
  attributes: true,
  attributeFilter: ["contenteditable"],
});

followPlugins();
const app = mount(App, {target: document.getElementById("app") as HTMLElement});

export default app;
