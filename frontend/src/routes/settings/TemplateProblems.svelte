<script lang="ts" module>
  // The loader's result for a plugin's templates (internal/plugin/ui.Set).
  export interface TemplateProblem {
    file: string;
    line: number;
    column: number;
    path: string;
    message: string;
    fix?: string;
    severity: "error" | "warning";
  }

  export interface TemplateFile {
    file: string;
    slot?: string;
    id?: string;
    loaded: boolean;
    errors: number;
    warnings: number;
  }

  export interface TemplateLoad {
    files: TemplateFile[] | null;
    problems: TemplateProblem[] | null;
    vocabulary: string;
  }
</script>

<script lang="ts">
  interface Props {
    ui: TemplateLoad;
  }

  let {ui}: Props = $props();

  let files = $derived(ui.files ?? []);
  let problems = $derived(ui.problems ?? []);
  let refused = $derived(files.filter((f) => !f.loaded).length);
  let byFile = $derived.by(() => {
    const groups = new Map<string, TemplateProblem[]>();
    for (const p of problems) {
      const list = groups.get(p.file) ?? [];
      list.push(p);
      groups.set(p.file, list);
    }
    return [...groups.entries()];
  });

  function position(p: TemplateProblem): string {
    return p.line > 0 ? `${p.line}:${p.column}` : "";
  }
</script>

<section class="space-y-3" aria-labelledby="template-problems-heading">
  <div class="flex items-baseline justify-between">
    <h3 id="template-problems-heading" class="text-sm font-medium text-fg">UI templates</h3>
    <span class="text-xs text-muted-foreground">{ui.vocabulary}</span>
  </div>

  {#if problems.length === 0}
    <p class="text-sm text-muted-foreground">
      {files.length} {files.length === 1 ? "template" : "templates"} loaded without problems.
    </p>
  {:else}
    <p class="text-sm" class:text-destructive={refused > 0} class:text-fg={refused === 0}>
      {#if refused > 0}
        Loaded with problems: {refused} of {files.length} {files.length === 1 ? "template was" : "templates were"} not loaded.
      {:else}
        Loaded with warnings.
      {/if}
    </p>
    {#each byFile as [file, list] (file)}
      <div class="border border-border rounded overflow-hidden">
        <div class="px-3 py-2 bg-surface text-xs font-mono text-fg">
          {file}: {list.length} {list.length === 1 ? "problem" : "problems"}
        </div>
        <ul class="divide-y divide-border">
          {#each list as p, i (i)}
            <li class="px-3 py-2 text-xs grid grid-cols-[4rem_1fr] gap-x-3">
              <span class="font-mono text-muted-foreground">{position(p)}</span>
              <div class="space-y-0.5 min-w-0">
                <div class="break-words">
                  {#if p.severity === "warning"}<span class="text-muted-foreground">warning: </span>{/if}
                  {#if p.path}<span class="font-mono text-muted-foreground">{p.path}: </span>{/if}
                  <span class:text-destructive={p.severity === "error"} class:text-fg={p.severity !== "error"}>{p.message}</span>
                </div>
                {#if p.fix}
                  <div class="text-muted-foreground break-words">{p.fix}</div>
                {/if}
              </div>
            </li>
          {/each}
        </ul>
      </div>
    {/each}
  {/if}
</section>
