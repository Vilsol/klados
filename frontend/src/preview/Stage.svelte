<script lang="ts">
  import {Dialog as Modal} from "bits-ui";
  import {onDestroy, untrack} from "svelte";
  import {FixtureCluster, installClusters} from "$lib/plugins/ui/host/__tests__/cluster";
  import {type ActionHost, Panel, type PanelHandlers} from "$lib/plugins/ui";
  import {DialogState} from "$lib/plugins/ui/dialog/state.svelte";
  import {panelMemory} from "$lib/plugins/ui/blocks/memory";
  import BlockValue from "$lib/plugins/ui/blocks/BlockValue.svelte";
  import {provideClient} from "$lib/realtime";
  import type {Action} from "$lib/plugins/ui/model";
  import {around, help, type Look, look, rows, type Seen, type Would, would} from "./api";
  import Stage from "./Stage.svelte";

  // One panel: the model that the server gives for what the user did in it.
  let {
    at,
    fixture,
    plugin,
    onseen,
    onwould,
    onclose,
  }: {
    at: Look;
    fixture: Awaited<ReturnType<typeof around>>;
    plugin: string;
    onseen: (seen: Seen) => void;
    onwould: (w: Would) => void;
    /** It is a dialog, and is put away. */
    onclose?: () => void;
  } = $props();

  let tabs = $state.raw<Record<string, string>>();
  let forms = $state.raw<Look["forms"]>();
  let expanded = $state.raw<Record<string, string[]>>();
  let dialog = $state.raw<Pick<Look, "dialog" | "params">>();
  let seen = $state.raw<Seen>();
  let problem = $state("");
  const now: Look = $derived({...at, tabs: tabs ?? at.tabs, forms: forms ?? at.forms, expanded: expanded ?? at.expanded});

  const cluster = untrack(() => new FixtureCluster(fixture, (query) => rows(now, query)));
  provideClient(cluster.client);
  // svelte-ignore state_referenced_locally
  installClusters(new Map([[fixture.place?.context ?? "", cluster]]));
  onDestroy(() => cluster.close());

  const id = $props.id();
  const scope = {kind: "preview", object: id};
  const memory = panelMemory(scope);

  let asked = 0;
  $effect(() => {
    const mine = ++asked;
    look(now).then(
      (got) => {
        if (mine === asked) {
          for (const [k, tab] of Object.entries(got.tabs ?? {})) {
            memory.setTab(k, tab);
          }
          seen = got;
          problem = "";
          onseen(got);
        }
      },
      (e: Error) => {
        if (mine === asked) {
          problem = e.message;
        }
      },
    );
  });

  const confirms = new Map<string, NonNullable<Action["confirm"]>>();
  function find(v: unknown): void {
    if (Array.isArray(v)) {
      v.forEach(find);
    } else if (v && typeof v === "object") {
      const a = v as Action;
      if (a.t === "action" && a.confirm) {
        confirms.set(a.k, a.confirm);
      }
      Object.values(v).forEach(find);
    }
  }
  $effect(() => find(seen?.model));

  /** Says what the action would do, after its question. */
  const actionHost: ActionHost = {
    shown: () => ({pluginName: plugin, slot: "", templateId: at.template, context: fixture.place?.context ?? "", revision: 1n}),
    run: async ({action, row, rows: picked, input, agreed}) => {
      const each = await Promise.all((picked ?? [row]).map((of) => would({...now, input}, action, of && "uid" in of ? of.uid : "", of && "key" in of ? of.key : "")));
      const w = each.find((one) => !one.error && !one.disabled) ?? each[0];
      if (w.error || w.disabled) {
        return {status: "refused", message: w.error ?? w.disabled};
      }
      const confirm = confirms.get(action);
      if (confirm && !agreed) {
        return {
          status: "confirm",
          question: {
            id: action,
            facts: {
              plugin,
              cluster: "preview",
              target: w.target,
              kind: w.kind,
              effect: "Nothing: this is a preview.",
              danger: w.kind === "delete",
              count: each.length,
            },
            label: w.label,
            title: confirm.title,
            body: confirm.body,
            confirmLabel: confirm.confirmLabel,
            typeToConfirm: confirm.typeToConfirm,
          },
        };
      }
      for (const one of each) {
        onwould(one);
      }
      return {status: "ok"};
    },
  };

  const handlers: PanelHandlers = {
    actionHost,
    onclose: () => onclose?.(),
    frame: untrack(() => onclose) && {
      state: new DialogState((update) => handlers.forms?.host?.send?.(update)),
      close: () => onclose?.(),
      done: () => onclose?.(),
    },
    onaction: (a) => {
      if (a.kind === "dialog") {
        dialog = {dialog: a.dialog, params: a.params};
      } else {
        const {t: _t, k, state: _state, label, kind, ...effect} = a;
        onwould({key: k, label, kind, effect});
      }
    },
    onselecttab: (k, id) => {
      tabs = {...(tabs ?? seen?.tabs), [k]: id};
    },
    onexpandrows: (k, open) => {
      expanded = {...expanded, [k]: open};
    },
    oncopy: async (text) => onwould({key: "", label: text, kind: "copy", effect: {text}}),
    onopen: (ref) => onwould({key: "", label: ref.text ?? ref.name ?? "", kind: "open", target: ref}),
    onexternal: (url) => onwould({key: "", label: url, kind: "external", effect: {url}}),
    onfilter: (gvr, key, value) =>
      onwould({key: "", label: `${key}=${value}`, kind: "navigate", effect: {gvr, labelSelector: `${key}=${value}`}}),
    forms: {
      sources: {help},
      host: {
        send: ({form = "", rev, values}) => {
          forms = {...forms, [form]: {rev, values}};
        },
      },
    },
  };
  const entry = $derived(seen?.model?.entry);
</script>

{#if problem}
  <p role="alert" class="text-sm text-destructive break-words">{problem}</p>
{:else if seen?.hidden}
  <p class="text-sm text-muted">Not shown: its <code>when</code> is false here.</p>
{:else if entry}
  <p class="flex items-center gap-2 text-sm">
    <span class="text-muted">{entry.category} /</span>{entry.label}
    {#if entry.badge}
      <BlockValue value={entry.badge} name={entry.label} />
    {/if}
  </p>
{:else if seen?.model && seen.model.blocks?.length === 0}
  <p class="text-sm text-muted">Nothing: no block of it is shown here.</p>
{:else if seen?.model}
  <svelte:boundary>
    <Panel model={seen.model} now={Date.parse(seen.now)} {plugin} {scope} place={fixture.place} {...handlers} />
    {#snippet failed(error, reset)}
      <p role="alert" class="text-sm text-destructive">
        The renderer failed: {String(error)} <button type="button" class="underline" onclick={reset}>Try again</button>
      </p>
    {/snippet}
  </svelte:boundary>
{:else if seen}
  <p class="text-sm text-muted">{seen.message || "Loading"}</p>
{/if}

{#if dialog}
  {@const at_ = {template: at.template, subject: at.subject, state: at.state, ...dialog}}
  <Modal.Root open onOpenChange={(open) => !open && (dialog = undefined)}>
    <Modal.Portal>
      <Modal.Overlay class="fixed inset-0 z-40 bg-black/50" />
      <Modal.Content
        class="plugin-ui fixed left-1/2 top-1/2 z-40 flex max-h-[85vh] w-[32rem] max-w-[calc(100vw-1rem)] -translate-x-1/2 -translate-y-1/2 flex-col overflow-y-auto rounded-lg border border-border bg-bg py-5 text-fg shadow-xl outline-none"
      >
        <Stage at={at_} {fixture} {plugin} onseen={() => undefined} {onwould} onclose={() => (dialog = undefined)} />
      </Modal.Content>
    </Modal.Portal>
  </Modal.Root>
{/if}
