<script lang="ts">
  import {onDestroy, untrack} from "svelte";
  import BlockState from "../blocks/BlockState.svelte";
  import CodeBlock from "../blocks/CodeBlock.svelte";
  import type {BlockCode} from "../model";
  import type {Shown} from "./HostObject.svelte";
  import {objectText} from "./object-text";
  import {RawObject} from "./raw-object.svelte";

  // An object, or the part of it at path, as lines of YAML that follow the cluster.
  let {shown, block, path}: {shown: Shown; block: Omit<BlockCode, "t">; path?: string} = $props();

  const raw = new RawObject();
  onDestroy(() => raw.close());
  const version = $derived(String(shown.obj.metadata?.resourceVersion ?? ""));
  $effect(() => {
    const v = version;
    // One that failed is read again when the cluster is back.
    void shown.recoveries;
    untrack(() => raw.read(shown.target, v));
  });

  const text = $derived.by(() => {
    try {
      return raw.current && {...objectText(raw.current, shown.target.gvr, path)};
    } catch (e) {
      return {error: (e as Error).message};
    }
  });
</script>

{#if raw.failure}
  <p role="status" class="text-xs text-warning break-words">{raw.current ? "This may be out of date" : "It could not be read"}: {raw.failure}</p>
{/if}
{#if !text}
  {#if !raw.failure}<BlockState type="code" state="pending" />{/if}
{:else if "error" in text}
  <BlockState type="code" state="error" error={text.error} />
{:else if text.text === undefined}
  <p class="text-xs text-muted">{shown.target.name} has nothing at {path}.</p>
{:else}
  <CodeBlock block={{...block, language: text.language === "base64" ? text.language : (block.language ?? text.language), t: "code", text: text.text, truncated: text.truncated}} />
  {#if text.hidden}<p class="text-xs text-muted">The values of a Secret are not shown here.</p>{/if}
{/if}
