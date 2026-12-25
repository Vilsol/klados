import type {QuestionFacts} from "./host";

// klados' own words of a question, as the native client has them
// (Question in internal/ui/panelview).

/** What it happens to. */
export function targetText({target, count}: Pick<QuestionFacts, "target" | "count">): string | undefined {
  if (count !== undefined && count > 1) {
    return `${count.toLocaleString()} objects`;
  }
  return target && [target.kind || target.gvr, [target.namespace, target.name].filter(Boolean).join("/")].filter(Boolean).join(" ");
}

const VERBS: Record<string, string> = {delete: "Delete", command: "Run", patch: "Change", apply: "Change"};

/** The word for a yes. */
export const questionVerb = ({kind, creates}: Pick<QuestionFacts, "kind" | "creates">): string => (creates ? "Create" : (VERBS[kind ?? ""] ?? "Continue"));

export function questionTitle(facts: QuestionFacts): string {
  const verb = questionVerb(facts);
  const object = targetText(facts);
  const then = (facts.then ?? []).map((step) => `, then ${questionVerb(step).toLowerCase()} ${targetText(step)}`).join("");
  return object && verb !== "Run" ? `${verb} ${object}${then}?` : `Let the plugin ${facts.plugin} do this?`;
}

/** All that klados will do, as lines of a name and a text. */
export function questionFacts(facts: QuestionFacts, own: boolean): [name: string, text: string][] {
  const {objects, leftOut, then = []} = facts;
  const lines: [string, string | undefined][] = [
    ["Change", facts.effect],
    objects?.length ? ["Objects", objects.join(", ")] : ["Object", targetText(facts)],
    ["Left out", leftOut?.map(({row, why}) => `${row} (${why})`).join("; ")],
    ...then.flatMap((step): [string, string | undefined][] => [
      ["Then", step.effect],
      ["Object", targetText(step)],
    ]),
    ["Cluster", facts.cluster],
    ["Plugin", own ? undefined : facts.plugin],
  ];
  return lines.filter((line): line is [string, string] => Boolean(line[1]));
}
