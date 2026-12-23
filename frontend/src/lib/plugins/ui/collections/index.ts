import {registerBlocks} from "../blocks/registry";
import ConditionsBlock from "./ConditionsBlock.svelte";
import ListBlock from "./ListBlock.svelte";
import StepsBlock from "./StepsBlock.svelte";
import TableBlock from "./TableBlock.svelte";
import TimelineBlock from "./TimelineBlock.svelte";
import TreeBlock from "./TreeBlock.svelte";

registerBlocks({table: TableBlock, list: ListBlock, conditions: ConditionsBlock, timeline: TimelineBlock, steps: StepsBlock, tree: TreeBlock});
