<script lang="ts" module>
  // Where the keyboard was last: a part that broke took that with it, if it is not there any more.
  let focused: EventTarget | null = null;
  document.addEventListener("focusin", (e) => {
    focused = e.target;
  });
  const focusLost = () => document.activeElement === document.body && focused instanceof Element && !focused.isConnected;
</script>

<script lang="ts">
  import {lostEdits, type Typed} from "@klados/ui/edits";
  import type {Snippet} from "svelte";
  import {log} from "$lib/caught";
  import Broken from "./Broken.svelte";

  // A part of the page. What fails while it is drawn, or in its effects, costs this part:
  // it has a few words in its place, and a button that makes it anew. Handlers, promises
  // and messages do not come here ($lib/caught).
  let {
    name,
    children,
    of,
    line = false,
    whole = false,
    class: look = "",
    again,
    onclose,
  }: {
    /** For the user: "the list". */
    name: string;
    children: Snippet;
    /** What it shows: another one is tried without being asked. */
    of?: unknown;
    /** There is room for one line only. */
    line?: boolean;
    /** It is the whole window. */
    whole?: boolean;
    /** Of what stands in its place. */
    class?: string;
    /** Done before it is made anew. */
    again?: () => void;
    /** It is a dialog, and this closes it. */
    onclose?: () => void;
  } = $props();

  let typed = $state.raw<Typed[]>([]);
  let focus = $state(false);
  // What was typed in it went back into it, unless it broke before.
  let untaken = (): Typed[] => [];
</script>

<svelte:boundary
  onerror={(e) => {
    typed = [...lostEdits(), ...untaken()];
    focus = focusLost();
    void log(name, e);
  }}
>
  {@render children()}
  {#snippet failed(error, reset)}
    <Broken {name} {error} {typed} {focus} {of} {line} {whole} class={look} {onclose} again={(back) => { untaken = back; again?.(); reset(); }} />
  {/snippet}
</svelte:boundary>
