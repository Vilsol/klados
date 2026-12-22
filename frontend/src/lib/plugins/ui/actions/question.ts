import type {QuestionFacts} from "./host";

const DEPENDENTS: Record<string, string> = {
  background: "what it owns goes with it",
  foreground: "after what it owns is gone",
  orphan: "what it owns stays",
};

/** What will happen, in the app's words; undefined when the host did not say. */
export function changeText(f: QuestionFacts): string | undefined {
  const part = f.subresource ? ` (its ${f.subresource})` : "";
  switch (f.change) {
    case "delete":
      return `Delete${f.propagation && DEPENDENTS[f.propagation] ? `, ${DEPENDENTS[f.propagation]}` : ""}`;
    case "patch":
      return `Change${part}`;
    case "apply":
      return `${f.exists === undefined ? "Create or change" : f.exists ? "Change" : "Create"}${part}`;
    case "command":
      return "Run a command of the plugin";
    default:
      return f.change;
  }
}

/** What it happens to. */
export function targetText({target, count}: QuestionFacts): string | undefined {
  if (count !== undefined && count > 1) {
    return `${count.toLocaleString()} objects`;
  }
  return target && [target.kind ?? target.gvr, [target.namespace, target.name].filter(Boolean).join("/")].filter(Boolean).join(" ");
}
