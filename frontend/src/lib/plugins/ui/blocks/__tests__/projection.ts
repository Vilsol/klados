import {within} from "@testing-library/svelte";

// The accessibility projection of PLUGIN_UI.md 14.5: what a user perceives of
// a drawn panel, as text and nodes with a role, a name and states, with no
// trace of the markup. Roles and names are computed by testing-library, by
// the ARIA rules a browser follows.

export interface ProjectedNode {
  role: string;
  name?: string;
  description?: string;
  level?: number;
  at?: string;
  value?: number | string;
  checked?: boolean;
  expanded?: boolean;
  selected?: boolean;
  current?: boolean;
  /** The order of the column: ascending, descending or none. */
  sort?: string;
  disabled?: boolean;
  busy?: boolean;
  pressed?: boolean;
  required?: boolean;
  invalid?: boolean;
  /** Nothing draws this element yet. */
  missing?: string;
  children?: Projected[];
}
export type Projected = string | ProjectedNode;

const ROLES = [
  "article",
  "blockquote",
  "button",
  "cell",
  "checkbox",
  "code",
  "columnheader",
  "combobox",
  "definition",
  "deletion",
  "dialog",
  "emphasis",
  "form",
  "grid",
  "gridcell",
  "group",
  "heading",
  "img",
  "insertion",
  "link",
  "list",
  "listitem",
  "log",
  "meter",
  "note",
  "progressbar",
  "radio",
  "radiogroup",
  "region",
  "row",
  "rowgroup",
  "searchbox",
  "separator",
  "status",
  "strong",
  "switch",
  "tab",
  "table",
  "tablist",
  "tabpanel",
  "term",
  "spinbutton",
  "textbox",
  "time",
  "tree",
  "treeitem",
] as const;
type Role = (typeof ROLES)[number];

/** Drawn as their content only: how a toolkit nests them says nothing to a user. */
const TRANSPARENT = new Set<string>(["emphasis", "strong", "rowgroup", "term", "definition"]);
/** Their name is their text; the content is not repeated. */
const LEAVES = new Set<string>(["button", "link", "img", "tab", "progressbar", "meter", "separator"]);

/** Their name is their content, which is listed anyway. */
const UNNAMED = new Set<string>(["row", "cell", "gridcell", "columnheader"]);

interface Computed {
  role: Role;
  name: string;
  description: string;
}

/** The times in the words of a chart are those of the user's clock. */
const untimed = (s: string) => s.replace(/^From [^.]* to [^.]*\./, "From <time> to <time>.");

const squash = (s: string) => s.replace(/\s+/g, " ").trim();
const said = (el: Element | null | undefined) =>
  squash([...(el?.childNodes ?? [])].map((n) => (n instanceof Element && n.getAttribute("aria-hidden") === "true" ? "" : (n.textContent ?? ""))).join(""));

function compute(root: HTMLElement): Map<Element, Computed> {
  const found = new Map<Element, Computed>();
  for (const role of ROLES) {
    within(root).queryAllByRole(role, {
      name: (name, el) => {
        found.set(el, {role, name: squash(name), description: ""});
        return true;
      },
    });
    within(root).queryAllByRole(role, {
      description: (description, el) => {
        const node = found.get(el);
        if (node) {
          node.description = squash(el.getAttribute("aria-description") ?? description);
        }
        return true;
      },
    });
  }
  // Masked text has no role by the rules, but is read as a text box.
  for (const el of root.querySelectorAll<HTMLInputElement>("input[type=password]")) {
    found.set(el, {role: "textbox", name: said(el.labels?.[0]), description: (el.getAttribute("aria-describedby") ?? "").split(" ").map((id) => said(document.getElementById(id))).join(" ").trim()});
  }
  return found;
}

const STATES = ["checked", "expanded", "selected", "disabled", "busy", "pressed", "required", "invalid"] as const;

function states(el: Element): Partial<ProjectedNode> {
  const out: Partial<ProjectedNode> = {};
  for (const s of STATES) {
    const v = el.getAttribute(`aria-${s}`);
    if (v === "true" || (v === "false" && s !== "busy" && s !== "disabled")) {
      out[s] = v === "true";
    }
  }
  if (el.matches(":disabled")) {
    out.disabled = true;
  }
  if (el.hasAttribute("aria-current")) {
    out.current = true;
  }
  out.sort = el.getAttribute("aria-sort") ?? undefined;
  const now = el.getAttribute("aria-valuenow");
  if (now !== null) {
    out.value = Number(now);
  }
  if (el instanceof HTMLTextAreaElement || (el instanceof HTMLInputElement && el.type === "text")) {
    out.value = el.value;
  } else if (el instanceof HTMLInputElement && ["radio", "checkbox"].includes(el.type)) {
    out.checked = el.checked;
  }
  return out;
}

/** Not for a user, or rows a view has not sent yet: their table is busy. */
const hidden = (el: Element) => el.getAttribute("aria-hidden") === "true" || el.hasAttribute("data-skeleton") || (el as HTMLElement).hidden || ["SCRIPT", "STYLE"].includes(el.tagName);

export function project(root: HTMLElement): Projected[] {
  const computed = compute(root);

  function children(el: Element): Projected[] {
    const out: Projected[] = [];
    let text = "";
    const flush = () => {
      const t = squash(text);
      if (t) {
        out.push(t);
      }
      text = "";
    };
    for (const child of el.childNodes) {
      if (child.nodeType === Node.TEXT_NODE) {
        text += child.textContent ?? "";
        continue;
      }
      if (!(child instanceof Element) || hidden(child)) {
        continue;
      }
      // Pieces of one sentence are one text; what stands on its own line is not.
      const inline = ["SPAN", "EM", "STRONG", "B", "I"].includes(child.tagName);
      for (const [i, node] of nodes(child).entries()) {
        if (typeof node === "string" && inline) {
          const lead = i === 0 && /^\s/.test(child.textContent ?? "") ? " " : "";
          const tail = /\s$/.test(child.textContent ?? "") ? " " : "";
          text += lead + node + tail;
        } else {
          flush();
          out.push(node);
        }
      }
      if (child.tagName === "BR") {
        text += " ";
      }
    }
    flush();
    return out;
  }

  function field(term: Element): ProjectedNode {
    const definition = term.nextElementSibling;
    const label = [...term.childNodes].find((n) => n.nodeType === Node.TEXT_NODE)?.textContent ?? "";
    return prune({role: "field", name: squash(label), description: computed.get(term)?.description, children: definition ? children(definition) : []});
  }

  function nodes(el: Element): Projected[] {
    if (hidden(el)) {
      return [];
    }
    if (el.hasAttribute("data-host-own")) {
      return [];
    }
    const missing = el.getAttribute("data-missing-element");
    if (missing) {
      return [{role: "missing", missing}];
    }
    const c = computed.get(el);
    if (c?.role === "term") {
      return [field(el)];
    }
    if (c?.role === "definition") {
      return [];
    }
    if (!c || TRANSPARENT.has(c.role)) {
      const inner = children(el);
      const only = inner.length === 1 ? inner[0] : undefined;
      const described = (el.getAttribute("aria-describedby") ?? "").split(" ").map((id) => (id && document.getElementById(id)?.textContent) || "");
      const more = squash([el.getAttribute("title") ?? "", ...described].join(" "));
      if (!only || !more) {
        return inner;
      }
      if (typeof only === "string") {
        return only.includes(more) ? inner : [{role: "text", name: only, description: more}];
      }
      return [{...only, description: only.description ? `${only.description}, ${more}` : more}];
    }
    if (c.role === "time") {
      // Its words are the locale's: each renderer's own tests check them.
      return [{role: "time", at: el.getAttribute("datetime") ?? ""}];
    }
    if (c.role === "code" || c.role === "insertion" || c.role === "deletion") {
      const inner = c.role === "code" ? [...el.children].flatMap(nodes) : [];
      if (inner.some((n) => typeof n !== "string")) {
        return [{role: "code", children: inner}];
      }
      return [{role: c.role, name: (el.textContent ?? "").replace(/\n$/, "")}];
    }
    const node: ProjectedNode = {role: c.role, name: c.name, description: c.name.includes(c.description) ? "" : untimed(c.description), ...states(el)};
    if (c.role === "heading") {
      node.level = Number(el.tagName.slice(1));
      node.children = children(el).filter((n) => typeof n !== "string");
    } else if (!LEAVES.has(c.role)) {
      if (UNNAMED.has(c.role)) {
        node.name = undefined;
      }
      node.children = children(el);
    }
    return [prune(node)];
  }

  function prune(node: ProjectedNode): ProjectedNode {
    const out: ProjectedNode = {role: node.role};
    for (const [key, v] of Object.entries(node)) {
      if (v !== undefined && v !== "" && !(Array.isArray(v) && v.length === 0)) {
        Object.assign(out, {[key]: v});
      }
    }
    return out;
  }

  return children(root);
}

/** JSON with a node per line where it fits, so that a golden reads as an outline. */
export function print(nodes: Projected[], indent = ""): string {
  const inner = `${indent}  `;
  const lines = nodes.map((n) => {
    if (typeof n === "string" || !n.children) {
      return inner + JSON.stringify(n);
    }
    const {children: kids, ...rest} = n;
    return `${inner}${JSON.stringify(rest).slice(0, -1)},"children":${print(kids, inner)}}`;
  });
  return lines.length > 0 ? `[\n${lines.join(",\n")}\n${indent}]` : "[]";
}
