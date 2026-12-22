<script lang="ts">
  import {AlertDialog} from "bits-ui";
  import {BUTTON, DANGER_FILLED, NORMAL} from "../ui/actions/styles";

  let {title, onanswer}: {title: string; onanswer: (discard: boolean) => void} = $props();
  let keep = $state<HTMLElement | null>(null);
</script>

<AlertDialog.Root bind:open={() => true, (open) => !open && onanswer(false)}>
  <AlertDialog.Portal>
    <AlertDialog.Overlay class="fixed inset-0 bg-black/50 z-40" />
    <AlertDialog.Content
      class="plugin-ui fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 flex flex-col gap-3 bg-bg text-fg border border-border rounded-lg shadow-xl p-5 w-96 max-w-[calc(100vw-1rem)]"
      onOpenAutoFocus={(e) => {
        e.preventDefault();
        keep?.focus();
      }}
    >
      <AlertDialog.Title class="text-base font-semibold">Discard changes?</AlertDialog.Title>
      <AlertDialog.Description class="text-sm break-words">What you entered in “{title}” is lost when it closes.</AlertDialog.Description>
      <div class="flex justify-end gap-2 flex-wrap">
        <AlertDialog.Cancel bind:ref={keep} class="{BUTTON.default} {NORMAL}">Keep editing</AlertDialog.Cancel>
        <button type="button" class="{DANGER_FILLED} {NORMAL}" onclick={() => onanswer(true)}>Discard</button>
      </div>
    </AlertDialog.Content>
  </AlertDialog.Portal>
</AlertDialog.Root>
