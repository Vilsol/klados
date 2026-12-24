import type {KubernetesResource} from "$lib/types";

/** Whether the pods with these labels are those of a workload. One without a selector has none. */
export function selectsLabels(workload: KubernetesResource, labels: Record<string, string> = {}): boolean {
  const selector = workload.spec?.selector;
  if (!selector) {
    return false;
  }
  const {matchLabels, matchExpressions} = selector;
  // That of a ReplicationController is the labels themselves.
  const equal = Object.entries(matchLabels || matchExpressions ? (matchLabels ?? {}) : selector);
  const expressions: {key: string; operator: string; values?: string[]}[] = matchExpressions ?? [];
  return (
    equal.length + expressions.length > 0 &&
    equal.every(([k, v]) => labels[k] === v) &&
    expressions.every(({key, operator, values = []}) => {
      switch (operator) {
        case "In":
          return key in labels && values.includes(labels[key]);
        case "NotIn":
          return !(key in labels && values.includes(labels[key]));
        case "Exists":
          return key in labels;
        default:
          return operator === "DoesNotExist" && !(key in labels);
      }
    })
  );
}
