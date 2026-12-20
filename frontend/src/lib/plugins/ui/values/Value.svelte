<script lang="ts" module>
  import type {Value} from "../model";

  // Values that are controls of their own: onClick would nest one in another.
  const OWN_CONTROLS = new Set<Value["t"]>(["ref", "link", "chips", "labels", "secret"]);
</script>

<script lang="ts">
  import BadgeValue from "./BadgeValue.svelte";
  import BoolValue from "./BoolValue.svelte";
  import ChipsValue from "./ChipsValue.svelte";
  import DurationValue from "./DurationValue.svelte";
  import type {ValueHandlers} from "./handlers";
  import Icon from "./Icon.svelte";
  import IconValue from "./IconValue.svelte";
  import ImageValue from "./ImageValue.svelte";
  import LabelsValue from "./LabelsValue.svelte";
  import LinkValue from "./LinkValue.svelte";
  import MeterValue from "./MeterValue.svelte";
  import NumberValue from "./NumberValue.svelte";
  import ProgressValue from "./ProgressValue.svelte";
  import QuantityValue from "./QuantityValue.svelte";
  import RefValue from "./RefValue.svelte";
  import SecretValue from "./SecretValue.svelte";
  import SparklineValue from "./SparklineValue.svelte";
  import StateMark from "./StateMark.svelte";
  import TextValue from "./TextValue.svelte";
  import TimeValue from "./TimeValue.svelte";

  // Any value of the model: its state (PLUGIN_UI.md 4.2), then onClick and
  // copy, then the type's own component. now is the parent's clock; table
  // selects table forms ("3d" rather than "3d ago"); name is the accessible
  // name of a bar or chart, usually the field's label; points feed a usage
  // sparkline.
  let {
    value,
    now,
    table = false,
    name,
    points,
    onaction,
    oncopy,
    onopen,
    onexternal,
    onfilter,
    reveal,
  }: {value: Value; now?: number; table?: boolean; name?: string; points?: number[]} & ValueHandlers = $props();

  const staleId = $props.id();
  const click = $derived(value.onClick && onaction && !OWN_CONTROLS.has(value.t) ? value.onClick : undefined);
</script>

{#snippet body()}
  {#if value.t === "text"}
    <TextValue {value} />
  {:else if value.t === "badge"}
    <BadgeValue {value} />
  {:else if value.t === "time"}
    <TimeValue {value} {now} {table} />
  {:else if value.t === "duration"}
    <DurationValue {value} {now} />
  {:else if value.t === "number"}
    <NumberValue {value} />
  {:else if value.t === "quantity"}
    <QuantityValue {value} />
  {:else if value.t === "bool"}
    <BoolValue {value} />
  {:else if value.t === "progress"}
    <ProgressValue {value} {now} {name} />
  {:else if value.t === "meter"}
    <MeterValue {value} {name} />
  {:else if value.t === "ref"}
    <RefValue {value} {onopen} />
  {:else if value.t === "link"}
    <LinkValue {value} {onexternal} />
  {:else if value.t === "chips"}
    <ChipsValue {value} {onopen} />
  {:else if value.t === "labels"}
    <LabelsValue {value} {oncopy} {onfilter} />
  {:else if value.t === "icon"}
    <IconValue {value} />
  {:else if value.t === "image"}
    <ImageValue {value} />
  {:else if value.t === "secret"}
    <SecretValue {value} {reveal} {oncopy} />
  {:else if value.t === "sparkline"}
    <SparklineValue {value} {name} {points} />
  {/if}
{/snippet}

{#snippet clickable()}
  {#if click && onaction}<button
      type="button"
      class="text-start cursor-pointer hover:underline rounded-sm focus-visible:outline-2 focus-visible:outline-accent"
      onclick={(e) => {
        e.stopPropagation();
        onaction(click);
      }}>{@render body()}</button
    >{:else}{@render body()}{/if}{#if value.copy !== undefined && oncopy && value.t !== "secret"}{@const text = value.copy}<button
      type="button"
      class="inline-flex items-center justify-center min-w-6 min-h-6 align-middle rounded text-muted hover:text-fg hover:bg-surface-hover cursor-pointer focus-visible:outline-2 focus-visible:outline-accent"
      aria-label="Copy {text}"
      title="Copy"
      onclick={(e) => {
        e.stopPropagation();
        oncopy(text);
      }}><Icon name="copy" size="xs" /></button
    >{/if}
{/snippet}

{#if value.state && value.state !== "stale"}
  <StateMark state={value.state} error={value.error} empty={value.empty} />
{:else if value.state === "stale"}
  <span class="inline-flex items-center gap-1" data-value-state="stale" aria-describedby={staleId}
    >{@render clickable()}<span class="inline-block w-1.5 h-1.5 rounded-full bg-muted shrink-0 motion-safe:animate-pulse" title="Updating" aria-hidden="true"
    ></span><span id={staleId} hidden>updating</span></span
  >
{:else}
  {@render clickable()}
{/if}
