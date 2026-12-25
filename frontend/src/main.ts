import "./lib/utils/leave-guard";
import "./lib/utils/webkit-keys";
import {mount} from "svelte";
import Root from "./Root.svelte";
import "@fontsource/jetbrains-mono";
import "./app.css";
import {catchAll, frames, said} from "$lib/caught";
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

// The console has all of it. The log, which users attach to bug reports, has no object
// (it may be a Secret), and of an error nothing that it quotes.
function text(a: unknown): string {
  if (a instanceof Error) {
    return [said(a), ...frames(a)].join("\n");
  }
  return typeof a === "object" && a !== null ? Object.prototype.toString.call(a) : String(a);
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

catchAll();
followPlugins();
const app = mount(Root, {target: document.getElementById("app") as HTMLElement});

export default app;
