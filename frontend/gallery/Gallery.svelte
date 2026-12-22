<script lang="ts">
  import {type ActionHost, Panel} from "$lib/plugins/ui/index";
  import type {PanelModel} from "$lib/plugins/ui/model";
  import {provideClient} from "$lib/realtime";
  import {viewClient} from "./view-client";

  // The conformance models drawn in a real browser, for shoot.mjs. Not part
  // of the app.
  let {only}: {only?: string} = $props();
  const models = import.meta.glob<PanelModel>("../../testdata/ui-conformance/{models,render}/**/model.json", {import: "default", eager: true});
  const cases = Object.entries(models)
    .map(([file, model]) => ({name: file.slice(file.indexOf("ui-conformance/") + 15, file.lastIndexOf("/")), model}))
    .filter((c) => !only || c.name === only);
  const nothing = () => undefined;
  provideClient(viewClient());
  const actionHost: ActionHost = {
    shown: () => ({pluginName: "example", slot: "detailTab", templateId: "t", context: "k1", revision: 1n}),
    run: async ({action, agreed}) =>
      agreed
        ? {status: "ok"}
        : {
            status: "confirm",
            question: {
              id: "q",
              facts: {
                plugin: "example",
                cluster: "prod-eu",
                target: {kind: "Kustomization", namespace: "flux-system", name: "apps"},
                change: "delete",
                propagation: "background",
                danger: true,
              },
              label: "Delete",
              title: "Delete apps and everything that it made?",
              body: "The objects of its inventory are deleted with it.",
              typeToConfirm: action.endsWith("delete") ? "apps" : undefined,
            },
          },
  };
</script>

<div data-gallery={cases.map((c) => c.name).join(" ")} class="p-4 flex flex-col gap-8">
  {#each cases as c (c.name)}
    <div data-case={c.name}>
      {#if !only}<p class="mb-2 text-xs font-mono text-muted">{c.name}</p>{/if}
      <Panel
        model={c.model}
        plugin="example"
        now={Date.parse("2026-12-20T12:00:00Z")}
        onaction={nothing}
        oncopy={nothing}
        onopen={nothing}
        onexternal={nothing}
        onfilter={nothing}
        onexpandrows={nothing}
        {actionHost}
      />
    </div>
  {/each}
</div>

<style>
  :global(html, body, #app) {
    height: auto !important;
    overflow: visible !important;
  }
</style>
