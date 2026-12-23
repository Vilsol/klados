// Host blocks (PLUGIN_UI.md 4.7 and code.source): the template says what to
// show, the app's own components show it.
import {registerBlocks} from "../blocks/registry";
import CodeSourceBlock from "./CodeSourceBlock.svelte";
import EventsBlock from "./EventsBlock.svelte";
import LogsBlock from "./LogsBlock.svelte";
import MetadataBlock from "./MetadataBlock.svelte";
import OverviewBlock from "./OverviewBlock.svelte";
import RelatedBlock from "./RelatedBlock.svelte";
import TerminalBlock from "./TerminalBlock.svelte";
import YamlBlock from "./YamlBlock.svelte";

registerBlocks({
  codeSource: CodeSourceBlock,
  events: EventsBlock,
  logs: LogsBlock,
  metadata: MetadataBlock,
  overview: OverviewBlock,
  related: RelatedBlock,
  terminal: TerminalBlock,
  yaml: YamlBlock,
});
