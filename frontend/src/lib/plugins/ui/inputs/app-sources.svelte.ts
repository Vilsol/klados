// The cluster data of the pickers, from the app's own stores and Session. The
// controls know only FormSources, so nothing else here reaches the transport.
import {create, fromJson, type JsonValue} from "@bufbuild/protobuf";
import {FilterTerm_Field, FilterTermSchema, ViewQuerySchema} from "../../../../gen/klados/v1/realtime_pb";
import type {RealtimeClient, Scheduler} from "$lib/realtime/client";
import {ViewStore} from "$lib/realtime/view-store.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {YamlSocket} from "$lib/yaml/ask";
import type {FormSources, PickItem, PickSource} from "./host";
import {refKey} from "./ref-key";

/** A resourcePicker's View (the model's view), searched by name on the server. */
export class ObjectSource implements PickSource {
  readonly #store: ViewStore;
  readonly #view: ReturnType<typeof fromJson<typeof ViewQuerySchema>>;

  constructor(client: RealtimeClient, view: Record<string, unknown>, scheduler?: Pick<Scheduler, "frame" | "setTimeout">) {
    this.#view = fromJson(ViewQuerySchema, view as JsonValue, {ignoreUnknownFields: true});
    this.#store = new ViewStore({client, scheduler});
    this.search("");
  }

  get total(): number {
    return this.#store.total;
  }

  get status(): string | undefined {
    const {body, shownStatus} = this.#store;
    if (body === "empty") {
      return "No objects match.";
    }
    return body === "skeleton" ? "Loading…" : shownStatus.message || shownStatus.label;
  }

  at(index: number): PickItem | undefined {
    const row = this.#store.rowAt(index);
    return row && {key: refKey(row), label: row.name, description: row.namespace || undefined};
  }

  search(text: string): void {
    const v = this.#view;
    const terms = [...(v.filter?.terms ?? [])];
    if (text.trim() !== "") {
      terms.push(create(FilterTermSchema, {field: FilterTerm_Field.NAME, value: text.trim()}));
    }
    this.#store.open({
      context: v.context,
      gvr: v.gvr,
      namespaces: v.namespaces,
      fieldSelector: v.fieldSelector,
      terms,
      cel: v.filter?.cel,
      sort: null,
      columnIds: [],
    });
  }

  viewport(first: number, count: number): void {
    this.#store.setViewport(first, count);
  }

  close(): void {
    this.#store.close();
  }
}

/** The sources of a panel on one cluster. */
export function appSources(client: RealtimeClient, context: string): FormSources {
  return {
    namespaces: () => {
      const names = clusterStore.getNamespaces(context);
      return names.length > 0 ? names : undefined;
    },
    objects: (view) => new ObjectSource(client, view),
    help: (schema) => new YamlSocket(typeof schema === "string" ? {of: "value", context, gvr: schema} : {of: "value", schema}),
  };
}
