<script lang="ts">
  import {getPanel} from "../blocks/context";
  import type {BlockForm} from "../model";
  import Form from "./Form.svelte";
  import type {FormHost} from "./host";

  let {block}: {block: BlockForm} = $props();

  const panel = getPanel();
  const host: FormHost = $derived({submit: ({action, values}) => panel.runner.submit(action, values).then((end) => end.refusal), ...panel.on.forms?.host});
</script>

<Form {block} {host} sources={panel.on.forms?.sources} />
