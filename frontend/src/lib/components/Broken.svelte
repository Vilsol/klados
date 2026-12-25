<script lang="ts">
  // Not from the package's index, which brings the editor and the terminal with it.
  import {copyText} from "@klados/ui/clipboard";
  import {confirmDiscardEdits, keepTyped, trackUnsavedEdits, type Typed} from "@klados/ui/edits";
  import {onMount, tick, untrack} from "svelte";
  import {mistake, notLoaded, OUTDATED} from "$lib/caught";

  // What stands where a part of the page was (Part.svelte), or would be if its code had
  // loaded. Nothing may fail here.
  let {
    name,
    error,
    typed = [],
    focus = false,
    of,
    line = false,
    whole = false,
    class: look = "",
    again,
    onclose,
  }: {
    name: string;
    error: unknown;
    /** What was typed in it. */
    typed?: Typed[];
    /** It had the keyboard. */
    focus?: boolean;
    of?: unknown;
    line?: boolean;
    whole?: boolean;
    class?: string;
    /** untaken is what takes back the texts that no editor took. */
    again: (untaken: () => Typed[]) => void;
    onclose?: () => void;
  } = $props();

  let element = $state<HTMLElement>();
  let first = $state<HTMLElement>();
  let copied = $state(-1);
  let closed = $state(false);
  let given = false;
  let before: Element | null = null;
  const id = $props.id();

  const outdated = $derived(notLoaded(error));
  const title = $derived(whole ? "Klados cannot draw this window" : outdated ? `Klados did not load ${name}` : `Klados failed to show ${name}`);
  const text = $derived(`${outdated ? OUTDATED : mistake(error)}${whole ? "What runs goes on." : "The rest goes on."}`);

  onMount(() => {
    if (focus || onclose) {
      before = document.activeElement;
      first?.focus();
    }
    // Whoever leaves is asked about the text, as while it was in its editor.
    const offs = typed.filter((t) => !t.stays).map((t) => trackUnsavedEdits(element as HTMLElement, () => !given, () => t));
    return () => offs.forEach((off) => void off());
  });

  // svelte-ignore state_referenced_locally
  const broke = of;
  $effect(() => {
    if (of !== broke) {
      untrack(() => again(() => []));
    }
  });

  function anew() {
    // An editor gets its text back once: it may be what the editor broke with.
    if (typed.some((t) => !t.stays && (t.again || !t.of)) && !confirmDiscardEdits(element)) {
      return;
    }
    given = true;
    const place = element?.closest(".contents")?.parentElement ?? element?.parentElement;
    again(keepTyped(typed.filter((t) => t.of && !t.again)));
    void tick().then(() => {
      if (document.activeElement === document.body) {
        place?.querySelector<HTMLElement>("button:enabled, input:enabled, [href], [tabindex='0']")?.focus();
      }
    });
  }

  function close() {
    if (confirmDiscardEdits(element)) {
      given = closed = !line; // one within a dialog goes with that, which may ask
      onclose?.();
      void tick().then(() => {
        if (document.activeElement === document.body && before instanceof HTMLElement) {
          before.focus();
        }
      });
    }
  }

  function copy(i: number) {
    copyText(typed[i].text).then(
      () => (copied = i),
      () => (copied = -1),
    );
  }

  const BUTTON = "shrink-0 text-xs px-2.5 py-1 rounded border border-border text-fg hover:bg-surface-hover transition-colors";
</script>

{#snippet buttons()}
  <button type="button" bind:this={first} class={BUTTON} onclick={anew}>{outdated ? "Try again" : whole ? "Draw it again" : "Open it again"}</button>
  {#if outdated || whole}<button type="button" class={BUTTON} onclick={() => location.reload()}>Load the page again</button>{/if}
  {#each typed as t, i (i)}
    <button type="button" class={BUTTON} onclick={() => copy(i)}>{copied === i ? "Copied" : typed.length > 1 ? `Copy your ${t.name}` : "Copy what you typed"}</button>
  {/each}
  {#if onclose}<button type="button" class={BUTTON} onclick={close}>Close</button>{/if}
{/snippet}

{#if closed}{:else if line}
  <div bind:this={element} title={text} data-broken={name} class="shrink-0 flex flex-wrap items-center gap-2 px-3 py-1 text-xs text-destructive border-b border-border bg-surface {look}">
    <span role="alert" class="min-w-0 break-words">{title}</span>
    {@render buttons()}
  </div>
{:else}
  <div class={onclose ? "fixed inset-0 z-50 flex items-center justify-center bg-black/50" : "contents"}>
    <div
      bind:this={element}
      role={onclose ? "alertdialog" : undefined}
      aria-label={onclose ? title : undefined}
      aria-describedby={onclose ? id : undefined}
      data-broken={name}
      class="flex flex-col items-center justify-center gap-3 p-6 text-center overflow-auto bg-bg text-fg {onclose
        ? 'max-w-md max-h-[85vh] rounded-lg border border-border shadow-xl'
        : whole
          ? 'h-screen'
          : 'h-full'} {look}"
    >
      <!-- Without the buttons: a screen reader would say all of it again when one of them becomes "Copied". -->
      <div role={onclose ? undefined : "alert"} class="flex flex-col items-center gap-3">
        <p class="text-base font-semibold break-words">{title}</p>
        <p {id} class="text-sm text-muted max-w-md break-words">{text}</p>
      </div>
      <div class="flex flex-wrap justify-center gap-1.5">{@render buttons()}</div>
    </div>
  </div>
{/if}
