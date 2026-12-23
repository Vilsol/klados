<script lang="ts">
  import {onMount} from "svelte";
  import {
    GetPluginSettingsSchema,
    GetPluginSettings,
    SetPluginSettings,
    ListPlugins,
  } from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
  import SchemaForm from "$lib/components/SchemaForm.svelte";
  import {getLogger} from "$lib/logger";
  import TemplateProblems, {type TemplateFailure, type TemplateLoad} from "./TemplateProblems.svelte";

  import {renderer} from "$lib/plugins/panels/renderer.svelte";
  import {slotRegistry} from "$lib/plugins/slots.svelte";

  const log = getLogger("settings");

  interface Props {
    pluginName: string;
  }

  let {pluginName}: Props = $props();

  const entry = $derived(slotRegistry.templates.find((t) => t.slot === "settings" && t.plugin === pluginName));
  const SettingsPanel = $derived(entry && renderer.use()?.SettingsPanel);

  let schema = $state<Record<string, unknown> | null>(null);
  let values = $state<Record<string, unknown>>({});
  let loading = $state<boolean>(true);
  let templates = $state<TemplateLoad | null>(null);
  let failures = $state<TemplateFailure[]>([]);

  onMount(() => {
    (async () => {
      try {
        const plugins = (await ListPlugins()) as {name: string; ui?: TemplateLoad; failures?: TemplateFailure[]}[];
        const plugin = plugins.find((p) => p.name === pluginName);
        templates = plugin?.ui ?? null;
        failures = plugin?.failures ?? [];
        const schemaStr = await GetPluginSettingsSchema(pluginName);
        if (schemaStr) {
          schema = JSON.parse(schemaStr) as Record<string, unknown>;
        }
        const settingsStr = await GetPluginSettings(pluginName);
        if (settingsStr) {
          values = JSON.parse(settingsStr) as Record<string, unknown>;
        }
      } catch (e) {
        log.error("Failed to load plugin settings", {error: String(e)});
      } finally {
        loading = false;
      }
    })();
  });

  function handleChange(key: string, value: unknown) {
    values = {...values, [key]: value};
    SetPluginSettings(pluginName, JSON.stringify(values));
  }
</script>

<div class="max-w-2xl space-y-6">
  <h2 class="text-base font-medium text-fg mb-4">{pluginName}</h2>

  {#if templates}
    <TemplateProblems ui={templates} {failures} />
  {/if}

  {#if loading}
    <p class="text-sm text-muted-foreground">Loading settings...</p>
  {:else if entry}
    {#if SettingsPanel}{#key entry.key}<SettingsPanel {entry} />{/key}
    {:else if renderer.failed}
      <p role="alert" class="text-sm text-destructive">
        This page could not be loaded. <button type="button" class="underline" onclick={() => renderer.retry()}>Try again</button>
      </p>{/if}
  {:else if !schema}
    <p class="text-sm text-muted-foreground">This plugin has no configurable settings.</p>
  {:else}
    <SchemaForm {schema} {values} onchange={handleChange} />
  {/if}
</div>
