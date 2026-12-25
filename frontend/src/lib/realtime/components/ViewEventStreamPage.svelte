<script lang="ts" module>
  import type {EventsFilter} from "$lib/event/event-stream.svelte";

  /** What the page of a cluster filtered by when it was left: whoever comes back from an object finds it. */
  const kept = new Map<string, EventsFilter>();
</script>

<script lang="ts">
  import {onDestroy, onMount, untrack} from "svelte";
  import {DetailDrawer} from "@klados/ui";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {descriptorRegistry} from "$lib/registry/index";
  import {registryLoaded} from "$lib/registry/loaded.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {offerCommands, type PageCommand} from "$lib/stores/page-commands.svelte";
  import {preferencesStore} from "$lib/stores/preferences.svelte";
  import {slotRegistry} from "$lib/plugins/slots.svelte.js";
  import {outage} from "$lib/utils/connection";
  import {GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import ColumnMenu from "$lib/components/ColumnMenu.svelte";
  import EventToolbar from "$lib/components/events/EventToolbar.svelte";
  import EventSeverityTimeline from "$lib/components/events/EventSeverityTimeline.svelte";
  import EventDetailPanel from "$lib/components/events/EventDetailPanel.svelte";
  import {ALL_EVENTS, EventStream, narrows} from "$lib/event/event-stream.svelte";
  import type {EventItem, SeenEvent} from "$lib/event/event-types";
  import EventTypeBadge from "$lib/event/EventTypeBadge.svelte";
  import type {KubernetesResource} from "$lib/types";
  import type {Row} from "../../../gen/klados/v1/realtime_pb";
  import {cellText, cellTimeMs, cellValue} from "../cells";
  import type {RealtimeClient} from "../client";
  import {take} from "../list-search";
  import {contextClient, provideClient} from "../index";
  import {detailCellIds} from "../live-detail";
  import {type K8sObject, ObjectStore, type ObjectTarget} from "../object-store.svelte";
  import {cellIds, ViewColumns} from "../view-columns.svelte";
  import {ViewStore} from "../view-store.svelte";
  import LiveResourceDetail from "./detail/LiveResourceDetail.svelte";
  import ViewCell from "./ViewCell.svelte";
  import ViewStatusChip from "./ViewStatusChip.svelte";
  import ViewTable from "./ViewTable.svelte";

  let {params = {}, client = contextClient()}: {params?: Record<string, string>; client?: RealtimeClient} = $props();
  // svelte-ignore state_referenced_locally
  provideClient(client);

  const ctxName = $derived(params.ctx ?? "");
  const EVENTS_GVR = "core.v1.events";
  /** What the drawer shows of a row. */
  const SEEN = ["Type", "Reason", "Object", "Message", "Count", "First seen", "Last seen"];

  $effect(() => { if (ctxName) clusterStore.setActiveContext(ctxName); });

  const stream = new EventStream();
  const store = new ViewStore({client: stream});
  const columns = new ViewColumns();
  onDestroy(() => { store.close(); stream.close(); });

  const columnKey = $derived(JSON.stringify([preferencesStore.prefs.userColumns?.[EVENTS_GVR], slotRegistry.getListColumns(EVENTS_GVR).map((c) => c.columnId), slotRegistry.getTemplates("listColumn", EVENTS_GVR).map((c) => c.id)]));
  $effect(() => {
    void columnKey;
    if (registryLoaded()) untrack(() => void columns.load(EVENTS_GVR));
  });
  // No event has an owner. The message takes the space that is left.
  const own = (c: {renderType: string}) => c.renderType !== "controlledBy";
  const visible = $derived(columns.visible.filter(own).map((c) => (c.id === "Message" ? {...c, grow: 8} : c)));

  // What a link to this page asks for, or else what it was left with.
  let filter = $state.raw(untrack(() => {
    const asked = take(ctxName, EVENTS_GVR);
    const types = asked?.types ?? ["Normal", "Warning"];
    return asked
      ? {...ALL_EVENTS, text: asked.search, hideWarnings: !types.includes("Warning"), hideNormal: !types.includes("Normal")}
      : (kept.get(ctxName) ?? ALL_EVENTS);
  }));
  $effect(() => { kept.set(ctxName, filter); });

  const selectedNs = $derived(clusterStore.getSelectedNamespaces(ctxName));
  $effect(() => {
    if (!ctxName || !columns.ready) return;
    const q = {
      context: ctxName, gvr: EVENTS_GVR, namespaces: [...selectedNs], terms: [], sort: columns.viewSort,
      columnIds: [...new Set([...SEEN, ...visible.flatMap(cellIds)])], events: filter,
    };
    untrack(() => store.open(q));
  });

  const status = $derived({...store.shownStatus, ...outage(clusterStore.connectionStatus?.[ctxName], store.shownStatus.phase, "rows")});
  const newestFirst = $derived(columns.sort?.columnId === "Last seen" && columns.sort.descending);
  const range = $derived(filter.to > filter.from ? {from: filter.from, to: filter.to} : null);
  const narrow = $derived(narrows(filter));

  let now = $state(Date.now());
  onMount(() => {
    const id = setInterval(() => { now = Date.now(); }, 1000);
    return () => clearInterval(id);
  });

  let columnMenuOpen = $state(false);
  $effect(() => {
    if (!columnMenuOpen) return;
    const close = () => { columnMenuOpen = false; };
    const timer = setTimeout(() => window.addEventListener("click", close, {once: true}), 0);
    return () => { clearTimeout(timer); window.removeEventListener("click", close); };
  });
  const idOf = (name: string) => columns.all.find((e) => e.col.name === name)?.col.id ?? name;
  function move(name: string, by: number) {
    const ids = visible.map((c) => c.id);
    const at = ids.indexOf(idOf(name));
    [ids[at], ids[at + by]] = [ids[at + by], ids[at]];
    columns.reorder(ids);
  }

  // The event in the drawer, as its row was, and what the row does not have.
  let selected = $state.raw<{uid: string; name: string; namespace: string; seen: SeenEvent} | null>(null);
  let involvedGVR = $state("");
  const objects = () => new ObjectStore({
    client,
    fallback: async (t: ObjectTarget) => ((await GetResource(t.context, t.gvr, t.namespace, t.name)) as K8sObject | null) ?? undefined,
  });
  const whole = untrack(objects);
  const involved = untrack(objects);
  onDestroy(() => { whole.close(); involved.close(); });
  const involvedItem = $derived(involvedGVR ? (involved.object ?? null) : null);
  const involvedDescriptor = $derived(involvedGVR && registryLoaded() ? descriptorRegistry.get(involvedGVR) : null);

  function openEvent(row: Row) {
    const text = (id: string) => cellText(store.cell(row, id));
    const [kind, name = ""] = text("Object").split("/");
    selected = {
      uid: row.uid, name: row.name, namespace: row.namespace,
      seen: {
        severity: text("Type") === "Warning" ? "Warning" : "Normal", reason: text("Reason"), kind, name, message: text("Message"),
        count: Number(cellValue(store.cell(row, "Count")) ?? 1), first: cellTimeMs(store.cell(row, "First seen")), last: cellTimeMs(store.cell(row, "Last seen")),
        grouped: filter.grouped,
      },
    };
    showInvolved("", "", "");
    whole.open({context: ctxName, gvr: EVENTS_GVR, namespace: row.namespace, name: row.name});
  }
  function showInvolved(gvr: string, namespace: string, name: string) {
    involvedGVR = gvr;
    if (!gvr) {
      involved.close();
      return;
    }
    involved.open({context: ctxName, gvr, namespace, name, cellIds: detailCellIds(registryLoaded() ? descriptorRegistry.get(gvr) : null)});
  }
  function closeDrawer() {
    selected = null;
    whole.close();
    showInvolved("", "", "");
  }
  $effect(() => {
    const phase = involved.status.phase;
    if (involvedGVR && !involved.object && (phase === "missing" || phase === "forbidden" || phase === "failed")) {
      notificationStore.push(phase === "missing" ? "Involved object not found" : involved.status.message, "error");
      untrack(() => showInvolved("", "", ""));
    }
  });

  const drawerItem = $derived.by(() => {
    if (involvedItem) return involvedItem;
    if (!selected) return null;
    const {uid, name, namespace} = selected;
    return {kind: "Event", metadata: {uid, name, namespace}} as Record<string, unknown>;
  });

  // The commands are those of the native client (offerEvents in internal/native/app/events.go).
  let toolbar = $state<ReturnType<typeof EventToolbar>>();
  let page = $state<HTMLElement>();
  const showAll = () => { filter = {...ALL_EVENTS, grouped: filter.grouped}; };
  const commands = $derived.by((): PageCommand[] => {
    if (selected) return [];
    const {answer} = stream;
    return [
      ...(narrow ? [{id: "all", label: "Show all events", run: showAll}] : []),
      ...(filter.hideNormal ? [] : [{id: "warnings", label: "Show only warnings", run: () => { filter = {...filter, hideNormal: true, hideWarnings: false}; }}]),
      ...(answer?.kinds.length ? [{id: "kinds", label: "Choose the kinds of objects of the events", run: () => toolbar?.pick("kinds")}] : []),
      ...(answer?.reasons.length ? [{id: "reasons", label: "Choose the reasons of the events", run: () => toolbar?.pick("reasons")}] : []),
      ...(answer?.timeline ? [{id: "time", label: "Choose a time of the events", run: () => page?.querySelector<HTMLElement>("[role=slider]")?.focus()}] : []),
      {id: "group", label: filter.grouped ? "Show every event by itself" : "Group the events by reason and object", run: () => { filter = {...filter, grouped: !filter.grouped}; }},
      ...(newestFirst && store.top > 0 ? [{id: "latest", label: "Jump to the latest events", run: () => store.toTop()}] : []),
    ];
  });
  onMount(() => offerCommands(() => commands));

  let list = $state<HTMLDivElement | undefined>();
  const focusRows = () => list?.querySelector<HTMLElement>("[role=grid]")?.focus();
</script>

<div class="flex flex-col h-full" bind:this={page}>
  <div class="shrink-0 px-4 py-3 border-b border-border flex items-center gap-2">
    <h1 class="text-sm font-semibold">Event Stream</h1>
    <span class="text-xs text-muted">{clusterStore.label(ctxName)}</span>
    <div class="flex-1"></div>
    <ViewStatusChip {status} />
  </div>

  {#if stream.answer?.timeline && store.body !== "status"}
    <EventSeverityTimeline
      timeline={stream.answer.timeline}
      since={stream.answer.since}
      {now}
      selectedWindow={range}
      onBrush={(w) => { filter = {...filter, from: w?.from ?? 0, to: w?.to ?? 0}; }}
      onlabels={(n) => { stream.labels = n; }}
      ondone={focusRows}
    />
  {/if}

  <EventToolbar
    bind:this={toolbar}
    {filter}
    answer={store.body === "rows" || store.body === "empty" ? stream.answer : undefined}
    onchange={(f) => { filter = f; }}
    above={newestFirst ? store.top : 0}
    onJumpToLatest={() => store.toTop()}
    {columnMenuOpen}
    onColumnMenuToggle={() => { columnMenuOpen = !columnMenuOpen; }}
    {now}
  />

  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    bind:this={list}
    class="flex-1 overflow-hidden relative"
    onkeydown={(e) => { if (e.key === "Escape" && range && !selected) { e.preventDefault(); filter = {...filter, from: 0, to: 0}; } }}
  >
    <ViewTable
      {store}
      columns={visible}
      pinnedIds={columns.pinnedIds()}
      sort={columns.sort}
      compact={columns.compact}
      label="events list"
      follows={newestFirst}
      emptyMessage={narrow ? "No events match what you filter by" : selectedNs.length > 0 ? `No events in ${selectedNs.join(", ")}` : "No events"}
      selectedRow={(row) => row.uid === selected?.uid}
      onrowclick={openEvent}
      onsort={(id, descending) => columns.setSort(id, descending)}
      onresize={(id, width) => columns.resize(id, width)}
      onreorder={(ids) => columns.reorder(ids)}
      onTogglePin={(id) => columns.setPinned(id, !columns.isPinned(id))}
      onHide={(id) => columns.setVisible(id, false)}
    >
      {#snippet emptyAction()}
        {#if narrow}
          <button
            type="button"
            onclick={showAll}
            class="px-3 py-1.5 text-sm border border-border rounded hover:bg-surface-hover transition-colors"
          >Show all events</button>
        {:else}
          <div class="text-xs text-muted">A cluster forgets an event some time after it was last seen.</div>
        {/if}
      {/snippet}
      {#snippet cell({row, column})}
        {#if column.id === "Type"}
          <EventTypeBadge severity={cellText(store.cell(row, "Type")) === "Warning" ? "Warning" : "Normal"} />
        {:else}
          <ViewCell
            cell={store.cell(row, column.id)}
            {column}
            {now}
            onnamespace={(ns) => clusterStore.setNamespaces(ctxName, [ns])}
            pluginHost={column.plugin || column.template ? {row, store, gvr: EVENTS_GVR, context: ctxName} : undefined}
          />
        {/if}
      {/snippet}
    </ViewTable>

    {#if columnMenuOpen}
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div class="absolute top-2 right-2 z-50" onclick={(e) => e.stopPropagation()} onkeydown={(e) => e.stopPropagation()}>
        <ColumnMenu
          visibleColumns={visible}
          allColumns={columns.all.filter((e) => own(e.col))}
          compact={columns.compact}
          onToggle={(name, shown) => columns.setVisible(idOf(name), shown)}
          onMove={(name, dir) => move(name, dir === "up" ? -1 : 1)}
          onReset={() => columns.reset()}
          onCompactChange={(v) => columns.setCompact(v)}
          gvr={EVENTS_GVR}
        />
      </div>
    {/if}

    {#if drawerItem}
      <DetailDrawer
        item={drawerItem}
        {ctxName}
        gvr={involvedItem ? involvedGVR : EVENTS_GVR}
        onclose={closeDrawer}
        onFetchResource={async () => involvedItem}
      >
        {#snippet children({obj}: {obj: Record<string, KubernetesResource>})}
          {#if involvedItem && involvedDescriptor}
            <LiveResourceDetail
              store={involved}
              {obj}
              descriptor={involvedDescriptor}
              {ctxName}
              gvr={involvedGVR}
              onopenresource={showInvolved}
            />
          {:else if selected}
            <EventDetailPanel
              seen={selected.seen}
              event={whole.object as EventItem | undefined}
              gone={whole.status.phase === "missing" || whole.status.phase === "deleted"}
              {now}
              onOpenInvolvedObject={(ref, gvr) => showInvolved(gvr, ref.namespace, ref.name)}
            />
          {/if}
        {/snippet}
      </DetailDrawer>
    {/if}
  </div>
</div>
