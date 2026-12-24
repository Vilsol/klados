const HIDDEN = /(?! )[\p{Cc}\p{Cf}\p{Co}\p{Z}\u034F\u115F\u1160\u17B4\u17B5\u2065\u3164\uFFA0]/gu;

/**
 * A name that a stranger chose, for a question, a title or a label of klados:
 * what a reader cannot see, takes for a space, or finds the rest of the sentence
 * turned around or broken by, is spelled out (\u202e). The twin of
 * internal/visible.
 */
export function visibleName(name: string): string {
  return name.replace(HIDDEN, (c) => `\\u${c.codePointAt(0)!.toString(16).padStart(4, "0")}`);
}
