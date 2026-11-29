<script lang="ts">
  function explode(): string {
    throw new Error("plugin broke");
  }
</script>

<span>{explode()}</span>
