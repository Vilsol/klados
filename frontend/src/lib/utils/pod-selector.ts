interface LabelSelector {
  matchLabels?: Record<string, string>;
  matchExpressions?: {key: string; operator: string; values?: string[]}[];
}

/** What the selector of a workload says of a pod's labels; null for one that names nothing, which is no selection of everything. */
export function podSelector(selector: LabelSelector | undefined): ((labels: Record<string, string>) => boolean) | null {
  const equal = Object.entries(selector?.matchLabels ?? {});
  const expressions = selector?.matchExpressions ?? [];
  if (equal.length === 0 && expressions.length === 0) {
    return null;
  }
  return (labels) =>
    equal.every(([k, v]) => labels[k] === v) &&
    expressions.every(({key, operator, values = []}) => {
      switch (operator) {
        case "In":
          return key in labels && values.includes(labels[key]);
        case "NotIn":
          return !(key in labels && values.includes(labels[key]));
        case "Exists":
          return key in labels;
        case "DoesNotExist":
          return !(key in labels);
        default:
          return false;
      }
    });
}
