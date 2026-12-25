import {untrack} from "svelte";
import {createSubscriber} from "svelte/reactivity";
import {contextClient} from "$lib/realtime";
import type {PanelHostInit, RealtimeClient} from "$lib/realtime/client";
import {PanelStore, type PanelTarget} from "$lib/realtime/panel-store.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {slotRegistry} from "../slots.svelte.js";
import {APP, type TemplateEntry} from "../template-entry";
import type {Action} from "../ui/model";
import {type PanelHandlers, type TablePage, type PanelPlace, type PanelScope, panelActions, panelForms} from "../ui";
import {panelKind} from "../ui/blocks/memory";
import type {FormHost} from "../ui/inputs/host";
import {appSources} from "../ui/inputs/app-sources.svelte";
import {handlersAt, type PanelAt} from "./handlers";
import {type DialogRequest, openDialog} from "./open-dialog";

/** The most chosen tabs and tables that a panel may have (MaxPanelTabs and MaxPanelTables in internal/realtime/panels.go). */
const MAX_TABS = 64;
const MAX_TABLES = 32;

type Table = Partial<TablePage> & {expanded?: string[]};

const latest = <T,>(all: Record<string, T>, k: string, v: T, max: number): Record<string, T> => {
  const {[k]: _, ...rest} = all;
  return Object.fromEntries([...Object.entries(rest), [k, v]].slice(-max));
};

const watchVisibility = createSubscriber((update) => {
  document.addEventListener("visibilitychange", update);
  return () => document.removeEventListener("visibilitychange", update);
});

function windowHidden(): boolean {
  watchVisibility();
  return document.hidden;
}

export interface PanelUse {
  entry: TemplateEntry;
  at: PanelAt;
  /** On screen, or needed to tell whether there is anything to show. */
  shown: boolean;
  /** The user can see it; without it, when shown. */
  visible?: boolean;
  /** The window's client; else the one of the components above. */
  client?: RealtimeClient;
  /** A page's, from its address. */
  params?: Record<string, unknown>;
  /** The template's dialog of that id, for the object with uid only. */
  dialog?: {id: string; params?: Record<string, unknown>; uid?: string};
  /** A form of it is drawn; returns what to do when it is no more. */
  onform?: FormHost["opened"];
  /** Its forms have no button of their own. */
  bare?: boolean;
}

/** What an action of a panel runs with. */
export interface ActionPanel {
  readonly store: PanelStore;
  readonly handlers: PanelHandlers;
  readonly place: PanelPlace;
}

/** A template's panel, open for as long as the component that asks for it. */
export interface OpenPanel extends ActionPanel {
  /** It is about the cluster, and that has no connection. */
  readonly offline: boolean;
  /** The first of it is on its way. */
  readonly loading: boolean;
  readonly scope: PanelScope;
  /** Opens it again after the server ended it. */
  reopen: () => void;
  /** The panel as it is now, for an action that outlives the component; it stays open until close. */
  keep: () => ActionPanel & {close: () => void};
}

const REOPEN_MS = 500;

/** Call during component init. */
export function usePanel(use: () => PanelUse): OpenPanel {
  const client = untrack(use).client ?? contextClient();
  const store = new PanelStore(client);
  const at = $derived(use().at);
  const plugin = $derived(use().entry.plugin);
  const slot = $derived(use().entry.slot);
  const dialog = $derived(use().dialog);
  const templateId = $derived(dialog ? `${use().entry.id}#${dialog.id}` : use().entry.id);
  // One string, so that an equal target is no change.
  const targetKey = $derived(JSON.stringify([plugin, slot, templateId, at.context, at.gvr, at.namespace, at.name, use().params]));
  const cluster = $derived(clusterStore.connectionStatus[at.context] ?? "disconnected");
  // A plugin's settings are about no cluster.
  const offline = $derived(at.context !== "" && !at.name && cluster === "disconnected");
  let chosen = $state.raw<{key: string; tabs: Record<string, string>; tables: Record<string, Table>}>({key: "", tabs: {}, tables: {}});
  const choice = () => (chosen.key === targetKey ? chosen : {key: targetKey, tabs: {}, tables: {}});
  const table = (k: string, change: Table) => {
    const now = choice();
    chosen = {...now, tables: latest(now.tables, k, {...now.tables[k], ...change}, MAX_TABLES)};
  };
  const hostKey = $derived(
    JSON.stringify({
      namespaces: clusterStore.getSelectedNamespaces(at.context),
      locale: navigator.language || "en",
      hidden: !use().shown || windowHidden(),
      tabs: choice().tabs,
      tables: choice().tables,
    }),
  );
  const target = (): PanelTarget => ({
    plugin,
    slot,
    templateId,
    context: at.context,
    object: {gvr: at.gvr, namespace: at.namespace, name: at.name},
    params: dialog?.params ?? use().params,
    host: JSON.parse(hostKey) as PanelHostInit,
  });
  let opened = "";
  let openedOn = "";
  let attempt = $state(0);
  // The server refuses a panel of a cluster that has no connection, and ends one that loses it.
  let shownLive = false;
  $effect(() => {
    if (!store.error) {
      shownLive ||= store.status.phase === "live";
      return;
    }
    if (cluster === "disconnected") {
      return;
    }
    if (cluster !== openedOn) {
      untrack(() => attempt++);
      return;
    }
    // A connection that new credentials replaced at once never shows as
    // disconnected here, so what was fine is opened again, once.
    if (shownLive) {
      shownLive = false;
      const timer = setTimeout(() => attempt++, REOPEN_MS);
      return () => clearTimeout(timer);
    }
  });
  $effect(() => {
    if (offline) {
      store.close();
      opened = "";
      return;
    }
    const key = `${attempt} ${targetKey}`;
    const host = JSON.parse(hostKey) as PanelHostInit;
    untrack(() => {
      if (key === opened) {
        store.setHost(host);
      } else {
        opened = key;
        openedOn = cluster;
        store.open(target());
      }
    });
  });
  let kept = false;
  $effect(() => () => {
    if (!kept) {
      store.close();
    }
  });

  // Whole objects change only with what they say, so blocks that read them do not start anew.
  const placeKey = $derived(JSON.stringify([at.context, at.gvr, at.namespace, at.name]));
  const place = $derived.by((): PanelPlace => {
    const [context, gvr, namespace, name] = JSON.parse(placeKey) as string[];
    return {context, object: {gvr, namespace, name}, access: plugin === APP ? "app" : ((slotRegistry.perms[plugin] ?? {}) as PanelPlace["access"])};
  });
  const actionHost = $derived.by(() => {
    void targetKey;
    return panelActions(store, untrack(target), dialog?.uid);
  });
  /** What an action asks for, with nothing in it that goes with this component. */
  const asked = ({dialog: id = "", params, label}: Action): DialogRequest => ({
    entry: use().entry,
    id,
    params,
    at: {...at},
    uid: dialog?.uid ?? store.state?.targetUid,
    client,
    label,
  });
  // Gone with it is what was revealed.
  const visible = $derived((use().visible ?? use().shown) && !windowHidden());
  const forms = $derived({host: {...panelForms(store), opened: use().onform, bare: use().bare}, sources: appSources(client, at.context)});
  const handlers = $derived<PanelHandlers>({
    ...handlersAt(
      plugin,
      () => at,
      (action) => void openDialog(asked(action)),
    ),
    actionHost,
    reveal: visible ? actionHost.secret : undefined,
    forms,
    onselecttab: (k, id) => {
      const now = choice();
      chosen = {...now, tabs: latest(now.tabs, k, id, MAX_TABS)};
    },
    onpage: table,
    onexpandrows: (k, expanded) => table(k, {expanded}),
  });

  return {
    store,
    get handlers() {
      return handlers;
    },
    get place() {
      return place;
    },
    get scope() {
      return {kind: panelKind(plugin, slot, templateId, at.gvr), object: `${at.context}/${at.namespace}/${at.name}`};
    },
    get loading() {
      return !offline && ["connecting", "reconnecting", "loading"].includes(store.status.phase);
    },
    get offline() {
      return offline;
    },
    reopen: () => {
      attempt++;
    },
    keep: () => {
      kept = true;
      // Nothing here may read the state of a component that has gone.
      const here = {...at};
      const {entry} = use();
      const app = handlersAt(
        entry.plugin,
        () => here,
        ({dialog: id = "", params, label}) => void openDialog({entry, id, params, at: here, uid: store.state?.targetUid, client, label}),
      );
      return {store, place, handlers: {...app, actionHost}, close: () => store.close()};
    },
  };
}
