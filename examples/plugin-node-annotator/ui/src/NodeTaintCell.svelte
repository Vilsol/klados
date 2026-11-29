<script lang="ts">
  // A list column component: value is the column's expr result
  // (plugins.nodeAnnotator.taintCount), inputs its declared inputs.
  let { value, inputs }: { value?: number; inputs?: { readiness?: string } } = $props()

  const count = $derived(typeof value === 'number' ? value : 0)
</script>

<span
  class="inline-flex items-center px-1.5 py-0.5 rounded text-xs font-medium border"
  class:text-destructive={count > 0}
  class:border-destructive={count > 0}
  class:text-muted={count === 0}
  class:border-border={count === 0}
  title={inputs?.readiness ?? ''}
>
  {count} {count === 1 ? 'taint' : 'taints'}
</span>
