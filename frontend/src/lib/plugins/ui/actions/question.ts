import type {QuestionFacts} from "./host";

/** What it happens to. */
export function targetText({target, count}: QuestionFacts): string | undefined {
  if (count !== undefined && count > 1) {
    return `${count.toLocaleString()} objects`;
  }
  return target && [target.kind ?? target.gvr, [target.namespace, target.name].filter(Boolean).join("/")].filter(Boolean).join(" ");
}
