<script lang="ts">
  import {type ClusterFixture, FixtureCluster, installClusters} from "$lib/plugins/ui/host/__tests__/cluster";
  import Fixture from "$lib/plugins/ui/host/__tests__/Fixture.svelte";
  import type {PanelModel} from "$lib/plugins/ui/model";

  // The conformance models drawn in a real browser, for shoot.mjs. Not part
  // of the app.
  let {only}: {only?: string} = $props();
  const models = import.meta.glob<PanelModel>("../../testdata/ui-conformance/{models,render}/**/model.json", {import: "default", eager: true});
  const fixtures = import.meta.glob<ClusterFixture>("../../testdata/ui-conformance/render/*/cluster.json", {import: "default", eager: true});
  const served = new Map<string, FixtureCluster>();
  installClusters(served);
  const cases = Object.entries(models)
    .map(([file, model]) => ({name: file.slice(file.indexOf("ui-conformance/") + 15, file.lastIndexOf("/")), model, fixture: fixtures[file.replace("model.json", "cluster.json")]}))
    .filter((c) => !only || c.name === only)
    .map((c) => {
      const cluster = c.fixture && new FixtureCluster(c.fixture);
      if (cluster) {
        served.set(c.fixture?.place?.context ?? "", cluster);
      }
      return {...c, client: cluster?.client};
    });
  const nothing = () => undefined;
</script>

<div data-gallery={cases.map((c) => c.name).join(" ")} class="p-4 flex flex-col gap-8">
  {#each cases as c (c.name)}
    <div data-case={c.name}>
      {#if !only}<p class="mb-2 text-xs font-mono text-muted">{c.name}</p>{/if}
      <Fixture
        client={c.client}
        place={c.fixture?.place}
        model={c.model}
        plugin="example"
        now={Date.parse("2026-12-20T12:00:00Z")}
        onaction={nothing}
        oncopy={nothing}
        onopen={nothing}
        onexternal={nothing}
        onfilter={nothing}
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
