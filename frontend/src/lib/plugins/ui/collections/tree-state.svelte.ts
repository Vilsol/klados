/** What the user opened and closed of a tree, by the keys of its nodes, kept until the panel closes. */
export class TreeState {
  open = $state<Record<string, boolean>>({});
}
