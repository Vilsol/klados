<script lang="ts">
  import {Search} from "lucide-svelte";

  let {value = $bindable(), name}: {value: string; name: string} = $props();
</script>

<label class="relative flex items-center min-w-0 w-48 max-w-full text-muted">
  <Search size={12} aria-hidden="true" class="absolute start-2 pointer-events-none" />
  <input
    type="search"
    bind:value
    aria-label="Search {name}"
    placeholder="Search"
    autocomplete="off"
    spellcheck="false"
    class="w-full min-h-6 bg-bg text-fg border border-border rounded ps-6 pe-2 py-0.5 text-xs placeholder:text-muted focus-visible:outline-2 focus-visible:outline-accent"
    onkeydown={(e) => {
      if (e.key === "Escape" && value) {
        e.stopPropagation();
        value = "";
      }
    }}
  />
</label>
