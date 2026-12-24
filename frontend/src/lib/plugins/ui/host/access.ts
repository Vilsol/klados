import {assertGVRPermission} from "../../permissions";
import type {PluginManifest} from "../../types/manifest";
import type {PanelPlace} from "../blocks/context";
import type {Block, Ref} from "../model";

// What a host block may show (PLUGIN_UI.md 4.7, "Permission rule"). The loader
// checks a template against the manifest; this holds the model to the same
// rules again. The context is the panel's: a model cannot name one.

/** The object a block shows. */
export interface Target {
  context: string;
  gvr: string;
  /** Empty for cluster-scoped kinds. */
  namespace: string;
  name: string;
  /** The panel's own object. */
  self: boolean;
}

export type Allowed = {target: Target; refused?: undefined} | {target?: undefined; refused: string};

type HostBlock = Extract<Block, {t: "events" | "logs" | "terminal" | "related" | "metadata" | "overview" | "yaml" | "code"}>;

const PODS = "core.v1.pods";
const EVENTS = "core.v1.events";

const NO_PLACE = "this place shows no cluster";

/** Why the plugin may not do verb on gvr; "" when it may. */
function denied(place: PanelPlace, plugin: string | undefined, gvr: string, verb: string): string {
  if (place.access === "app") {
    return "";
  }
  try {
    assertGVRPermission({name: plugin ?? "", permissions: place.access ?? {}} as PluginManifest, gvr, verb);
    return "";
  } catch (e) {
    return (e as Error).message;
  }
}

function without(place: PanelPlace, plugin: string | undefined, flag: "logs" | "exec"): string {
  return place.access === "app" || place.access?.[flag] ? "" : `plugin "${plugin ?? ""}" is not permitted to ${flag === "logs" ? "read logs" : "open shells"}`;
}

function resolve(place: PanelPlace, ref: Ref | undefined): Allowed {
  if (!ref?.gvr || !ref.name) {
    return {refused: "it names no object"};
  }
  if (ref.served === false) {
    return {refused: `this cluster does not serve ${ref.gvr}`};
  }
  const own = place.object;
  const namespace = ref.namespace ?? "";
  const self = own?.gvr === ref.gvr && (own.namespace ?? "") === namespace && own.name === ref.name;
  return {target: {context: place.context, gvr: ref.gvr, namespace, name: ref.name, self}};
}

export function allowed(place: PanelPlace | undefined, plugin: string | undefined, block: HostBlock): Allowed {
  if (!place?.context) {
    return {refused: NO_PLACE};
  }
  const pods = block.t === "logs" || block.t === "terminal";
  const a = resolve(place, pods ? block.pod : block.t === "code" ? block.source : block.for);
  const t = a.target;
  if (!t) {
    return a;
  }
  let refused = "";
  if (pods) {
    refused = without(place, plugin, block.t === "logs" ? "logs" : "exec") || (t.gvr === PODS ? "" : `${t.gvr} is not a pod`);
  } else if (!t.self) {
    if (block.t === "related" || block.t === "metadata" || block.t === "overview") {
      refused = `a ${block.t} block shows only the panel's own object`;
    } else if (block.t === "events") {
      refused = denied(place, plugin, EVENTS, "list") || denied(place, plugin, EVENTS, "watch");
    } else {
      refused = denied(place, plugin, t.gvr, "get");
    }
  }
  return refused ? {refused} : a;
}

/** The events of many objects, which the host chose by the plugin's permissions; "" when it may read events. */
export function allowedEvents(place: PanelPlace | undefined, plugin: string | undefined): string {
  if (!place?.context) {
    return NO_PLACE;
  }
  return denied(place, plugin, EVENTS, "list") || denied(place, plugin, EVENTS, "watch");
}

/** The pods a logs block selects by label. */
export function allowedSelector(place: PanelPlace | undefined, plugin: string | undefined, namespace: string): string {
  if (!place?.context) {
    return NO_PLACE;
  }
  return without(place, plugin, "logs") || (namespace ? "" : "it names no namespace");
}

/** Why the block's object cannot be edited here; "" when it can. */
export function editRefused(place: PanelPlace, plugin: string | undefined, t: Target): string {
  return denied(place, plugin, t.gvr, "update");
}
