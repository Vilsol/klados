import type {QuestionFacts} from "./host";

// klados' own words of a question, as the native client has them
// (Question in internal/ui/panelview).

/** What it happens to. */
export function targetText({target, count}: QuestionFacts): string | undefined {
  if (count !== undefined && count > 1) {
    return `${count.toLocaleString()} objects`;
  }
  return target && [target.kind || target.gvr, [target.namespace, target.name].filter(Boolean).join("/")].filter(Boolean).join(" ");
}

const VERBS: Record<string, string> = {delete: "Delete", command: "Run", patch: "Change", apply: "Change"};

/** The word for a yes. */
export const questionVerb = ({kind, creates}: QuestionFacts): string => (creates ? "Create" : (VERBS[kind ?? ""] ?? "Continue"));

export function questionTitle(facts: QuestionFacts): string {
  const verb = questionVerb(facts);
  const object = targetText(facts);
  return object && verb !== "Run" ? `${verb} ${object}?` : `Let the plugin ${facts.plugin} do this?`;
}
