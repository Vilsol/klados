import {push} from "svelte-spa-router";
import {copyText} from "@klados/ui";
import {GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import {paths} from "$lib/paths";
import {handSearch} from "$lib/realtime/list-search";
import {descriptorRegistry} from "$lib/registry";
import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";
import {portForwardDialogStore} from "$lib/stores/portForwardDialog.svelte";
import {serverMessage} from "$lib/utils/errors";
import {openLink} from "$lib/utils/links";
import {panelKind, wantTab} from "../ui/blocks/memory";
import type {Action, Ref} from "../ui/model";
import type {ValueHandlers} from "../ui/values";

const EVENTS = "core.v1.events";

/** Where the app shows a template: its object, if it is about one, and how that page opens others. */
export interface PanelAt {
  /** Context id. */
  context: string;
  gvr: string;
  namespace: string;
  name: string;
  /** Opens an object beside this one (the drawer); else the detail page. */
  onopenresource?: (gvr: string, namespace: string, name: string) => void;
  /** Shows another tab of the same page; in a list there is none, and the object is opened. */
  ontab?: (tab: string) => void;
  /** Shows a container of the object in the page's own tab for logs or terminal; false when it has none. */
  oncontainer?: (panel: string, container: string) => boolean;
}

/** A label selector as a search of the list, which knows no sets. */
function searchOf(selector: string | undefined): string[] {
  return (selector ?? "")
    .split(",")
    .map((s) => s.trim())
    .filter((s) => s && !/[\s()]/.test(s))
    .map((s) => (s.includes("!=") ? `-label:${s.replace("!=", "=")}` : `label:${s.replace("==", "=")}`));
}

function toList(context: string, gvr: string, search: string): void {
  if (search) {
    handSearch(context, gvr, search);
  }
  push(paths.list(context, gvr));
}

/** Opens the object of a reference, which may be one that a list's cell holds: with a kind only, or a namespace too many. */
export function open(at: Pick<PanelAt, "context" | "onopenresource">, ref: Ref, page = false): void {
  const {name = ""} = ref;
  const gvr = ref.gvr || descriptorRegistry.gvrOf(ref);
  if (!gvr) {
    notificationStore.push(`Kind ${ref.kind ?? ""} is not served by this cluster`, "warning");
    return;
  }
  const namespace = descriptorRegistry.isClusterScoped(gvr) ? "" : (ref.namespace ?? "");
  if (page || !at.onopenresource) {
    push(paths.detail(at.context, gvr, namespace, name));
  } else {
    at.onopenresource(gvr, namespace, name);
  }
}

function navigate(at: PanelAt, plugin: string, to: NonNullable<Action["navigate"]>): void {
  if (to.namespaces) {
    clusterStore.setNamespaces(at.context, to.namespaces);
  }
  switch (to.to) {
    case "list":
      toList(at.context, to.gvr ?? at.gvr, [...searchOf(to.labelSelector), to.search ?? ""].join(" ").trim());
      return;
    case "events":
      if (to.search || to.types) {
        handSearch(at.context, EVENTS, to.search ?? "", to.types);
      }
      push(paths.events(at.context));
      return;
    case "overview":
      push(paths.cluster(at.context));
      return;
    case "tab":
      if (at.ontab) {
        at.ontab(to.tab ?? "");
      } else {
        open(at, at);
      }
      return;
    default:
      if (to.tab) {
        wantTab(panelKind(plugin, "page", to.page ?? ""), to.tab);
      }
      push(paths.page(at.context, plugin, to.page ?? "", to.params));
  }
}

async function openPanel(at: PanelAt, action: Action): Promise<void> {
  const {panel, container} = action;
  const ref = action.target ?? action.ref ?? at;
  const [gvr, namespace, name] = [ref.gvr ?? at.gvr, ref.namespace ?? "", ref.name ?? ""];
  if (!panel) {
    return;
  }
  if (panel === "portForward") {
    portForwardDialogStore.target = {context: at.context, gvr, namespace, name, port: action.port ?? 0};
    return;
  }
  if (gvr === at.gvr && namespace === at.namespace && name === at.name && at.oncontainer?.(panel, container ?? "")) {
    return;
  }
  const logs = gvr === "core.v1.pods" ? "logs" : "aggregate-logs";
  const kind = panel === "logs" ? logs : panel === "edit" ? "yaml" : panel;
  try {
    // The YAML editor reads the object itself.
    const obj = kind === "yaml" ? {metadata: {name, namespace}} : ((await GetResource(at.context, gvr, namespace, name)) as Record<string, unknown>);
    const resourceKind = "kind" in ref && ref.kind ? ref.kind : (gvr.split(".").at(-1) ?? "");
    bottomPanelStore.addTab({kind, container, resourceKind, resourceName: name, ctxName: at.context, gvr, namespace, name, obj});
  } catch (e) {
    notificationStore.error(`Could not open ${name}`, serverMessage(e));
  }
}

/** What the app does for the values and actions of a template of plugin shown at at, whose dialogs ondialog opens. */
export function handlersAt(plugin: string, at: () => PanelAt, ondialog: (action: Action) => void): ValueHandlers {
  return {
    oncopy: copyText,
    onexternal: (url) => void openLink(url),
    onopen: (ref, event) => open(at(), ref, event.ctrlKey || event.metaKey),
    onfilter: (gvr, key, value) => toList(at().context, gvr, `label:${key}=${value}`),
    onaction: (action) => {
      switch (action.kind) {
        case "open":
          if (action.ref) {
            open(at(), action.ref, action.in === "page");
          }
          return;
        case "navigate":
          if (action.navigate) {
            navigate(at(), plugin, action.navigate);
          }
          return;
        case "external":
          void openLink(action.url ?? "");
          return;
        case "openPanel":
          void openPanel(at(), action);
          return;
        case "dialog":
          ondialog(action);
          return;
        default:
      }
    },
  };
}
