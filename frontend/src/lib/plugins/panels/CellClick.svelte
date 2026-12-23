<script lang="ts">
  import {untrack} from "svelte";
  import type {RealtimeClient} from "$lib/realtime/client";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import type {TemplateEntry} from "../template-entry";
  import {whyOff} from "../ui/actions/state";
  import ActionScope from "./ActionScope.svelte";
  import type {PanelAt} from "./handlers";
  import {usePanel} from "./use-panel.svelte";

  // A click on a list's cell. The engine computes the cells of a listColumn and
  // knows no actions: a panel of the template, opened for the row's object, does.
  let {entry, at, uid, client, label, ondone}: {entry: TemplateEntry; at: PanelAt; uid: string; client: RealtimeClient; label: string; ondone: () => void} = $props();
  const panel = usePanel(() => ({entry, at, shown: true, client}));
  let scope = $state<ReturnType<typeof ActionScope>>();
  let answered = false;

  $effect(() => {
    const {model, state, status} = panel.store;
    const waits = model ? model.value?.state === "pending" : ["loading", "connecting", "reconnecting"].includes(status.phase);
    if (!answered && scope && !waits) {
      answered = true;
      const action = model?.value?.onClick;
      const why = !model ? status.message : state?.targetUid !== uid ? `${at.name} is not the object you clicked any more` : action ? whyOff(action) : `Not for ${at.name}`;
      untrack(() => {
        if (why === undefined && action) {
          void scope?.runner.run(action).finally(ondone);
        } else {
          notificationStore.push(`${label}: ${why}`, "warning");
          ondone();
        }
      });
    }
  });
</script>

<ActionScope bind:this={scope} {panel} plugin={entry.plugin} />
