<script lang="ts">
  import {Icon} from "../values";

  let {reason}: {reason: string} = $props();
</script>

<p class="flex items-start gap-2 text-sm rounded border border-warning/30 bg-warning/20 text-warning px-3 py-2" role="note">
  <Icon name="lock" class="mt-0.5" />{reason}
</p>
