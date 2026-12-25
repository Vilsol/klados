<script lang="ts">
  import {about, type About, around, type Look, onchange, type Seen, type Would} from "./api";
  import Stage from "./Stage.svelte";

  const WIDTHS = {narrow: "17.5rem", wide: "60rem", full: "100%"};

  let plugin = $state.raw<About>();
  let lost = $state("");
  let template = $state("");
  let subject = $state("");
  let shows = $state("");
  let width = $state<keyof typeof WIDTHS>("wide");
  let light = $state(false);
  let rtl = $state(false);
  let seen = $state.raw<Seen>();
  let log = $state.raw<Would[]>([]);

  const current = $derived(plugin?.templates.find((t) => t.template === template) ?? plugin?.templates[0]);
  const chosen = $derived(current?.subjects.includes(subject) ? subject : (current?.subjects[0] ?? ""));
  const at = $derived<Look | undefined>(current && chosen ? {template: current.template, subject: chosen, state: shows} : undefined);
  const clean = $derived((plugin?.problems.length ?? 0) + (seen?.failed.length ?? 0) === 0);
  const key = $derived(JSON.stringify([plugin?.revision, at]));

  $effect(() =>
    onchange(() => {
      about().then(
        (got) => {
          plugin = got;
          lost = "";
        },
        (e: Error) => {
          lost = e.message;
        },
      );
    }),
  );
  $effect(() => {
    document.documentElement.classList.toggle("dark", !light);
    document.documentElement.classList.toggle("light", light);
  });
  $effect(() => {
    document.title = plugin ? `${plugin.name} – preview` : "Plugin preview";
  });

  const button = "rounded border border-border px-2 py-1 text-xs hover:bg-surface-hover aria-pressed:bg-accent aria-pressed:text-accent-fg";
  const names: Record<string, string> = {
    "": "As it is",
    loading: "Loading",
    error: "Failed",
    stale: "Out of date",
    empty: "Empty",
    readOnly: "Read-only",
  };
</script>

<div class="grid h-screen grid-cols-[16rem_1fr] bg-bg text-fg">
  <nav aria-label="Templates" class="overflow-y-auto border-e border-border p-3">
    <h1 class="mb-3 text-sm font-semibold">{plugin?.name ?? ""} <span class="font-normal text-muted">{plugin?.version ?? ""}</span></h1>
    <ul class="flex flex-col gap-1">
      {#each plugin?.templates ?? [] as t (t.template)}
        <li>
          <button
            type="button"
            aria-current={t === current ? "true" : undefined}
            class="w-full rounded px-2 py-1 text-start text-sm hover:bg-surface-hover aria-[current]:bg-surface-hover"
            onclick={() => {
              template = t.template;
              log = [];
            }}
          >
            {t.label || t.template.split("/")[1]}
            <span class="block truncate text-xs text-muted">{[t.slot, ...(t.gvrs ?? []).map((g) => g.split(".").at(-1))].join(" ")}</span>
          </button>
        </li>
      {/each}
    </ul>
  </nav>

  <main class="flex min-w-0 flex-col overflow-hidden">
    <div role="toolbar" aria-label="How it is shown" class="flex flex-wrap items-center gap-2 border-b border-border p-2">
      <label class="flex items-center gap-1 text-xs text-muted">
        For
        <select
          class="rounded border border-border bg-surface px-1 py-1 text-xs text-fg"
          value={chosen}
          onchange={(e) => (subject = e.currentTarget.value)}
        >
          {#each current?.subjects ?? [] as s (s)}
            <option>{s}</option>
          {/each}
        </select>
      </label>
      <span class="flex gap-1" role="group" aria-label="State">
        {#each ["", ...(plugin?.states ?? [])] as s (s)}
          <button type="button" class={button} aria-pressed={shows === s} onclick={() => (shows = s)}>{names[s] ?? s}</button>
        {/each}
      </span>
      <span class="flex gap-1" role="group" aria-label="Width">
        {#each Object.keys(WIDTHS) as w (w)}
          <button type="button" class={button} aria-pressed={width === w} onclick={() => (width = w as keyof typeof WIDTHS)}>{w}</button>
        {/each}
      </span>
      <button type="button" class={button} aria-pressed={light} onclick={() => (light = !light)}>Light</button>
      <button type="button" class={button} aria-pressed={rtl} onclick={() => (rtl = !rtl)}>Right to left</button>
    </div>

    <div class="min-h-0 flex-1 overflow-auto p-4">
      {#if lost || plugin?.error}
        <p role="alert" class="text-sm text-destructive">{lost ? `The preview does not answer: ${lost}` : plugin?.error}</p>
      {/if}
      {#if at}
        {#key key}
          {#await around(at) then fixture}
            <div data-stage dir={rtl ? "rtl" : "ltr"} style:max-width={WIDTHS[width]}>
              <Stage
                {at}
                {fixture}
                plugin={plugin?.name ?? ""}
                onseen={(s) => (seen = s)}
                onwould={(w) => (log = [w, ...log].slice(0, 20))}
              />
            </div>
          {:catch e}
            <p role="alert" class="text-sm text-destructive">{(e as Error).message}</p>
          {/await}
        {/key}
      {:else if current}
        <p class="text-sm text-muted">
          There is nothing to show it for. Write a case in testdata/ui/{current.template}/, or start the preview with --object or
          --fake-cluster.
        </p>
      {/if}
    </div>

    <div class="grid max-h-[35vh] grid-cols-2 gap-4 overflow-auto border-t border-border p-3 text-xs">
      <section aria-label="Problems">
        <h2 class="mb-1 font-semibold">Problems</h2>
        <ul class="flex flex-col gap-1">
          {#each plugin?.problems ?? [] as p, i (i)}
            <li class={p.severity === "error" ? "text-destructive" : "text-muted"}>
              <span class="font-mono">{p.file}{p.line ? `:${p.line}:${p.column}` : ""}</span>
              {p.message}{p.fix ? `; ${p.fix}` : ""}
            </li>
          {/each}
          {#each seen?.failed ?? [] as f, i (i)}
            <li class="text-destructive"><span class="font-mono">{f.file}:{f.line}:{f.column}</span> <code>{f.expr}</code>: {f.message}</li>
          {/each}
          {#if clean}
            <li class="text-muted">None</li>
          {/if}
        </ul>
        <h2 class="mb-1 mt-3 font-semibold">What a screen reader is told</h2>
        <pre class="whitespace-pre-wrap font-mono text-muted">{seen?.outline ?? ""}</pre>
      </section>
      <section aria-label="Actions">
        <h2 class="mb-1 font-semibold">What a click would do</h2>
        <ul class="flex flex-col gap-2" aria-live="polite">
          {#each log as w, i (log.length - i)}
            <li>
              <strong>{w.label}</strong>
              would {w.kind}
              {w.target ? `${w.target.kind ?? w.target.gvr ?? ""} ${w.target.name ?? ""}` : (w.row ?? "")}
              <pre class="whitespace-pre-wrap font-mono text-muted">{JSON.stringify({...w.effect, onSuccess: w.onSuccess, then: w.then}, null, 2)}</pre>
            </li>
          {:else}
            <li class="text-muted">Nothing here changes anything. Click an action to see.</li>
          {/each}
        </ul>
      </section>
    </div>
  </main>
</div>
