/** How the user looks at a graph, kept until the panel closes. */
export class GraphState {
  /** As a list of its nodes. */
  list = $state(false);
  /** The key of the node that the keyboard was at last. */
  node = $state<string>();
}
