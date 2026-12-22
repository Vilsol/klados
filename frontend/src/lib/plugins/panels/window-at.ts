import type {PanelAt} from "./handlers";

/** Where a template is that is about no object, or about the kind gvr only. */
export const windowAt = (context: string, gvr = ""): PanelAt => ({context, gvr, namespace: "", name: ""});
