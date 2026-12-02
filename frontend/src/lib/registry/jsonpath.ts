// Printer-column JSONPath to CEL. internal/resource/jsonpath/jsonpath.go is
// the Go port; testdata/discovery_descriptors.json (generator.golden.test.ts)
// keeps the two identical, so change both together.
//
// The dialect is client-go's util/jsonpath: the API server only checks that a
// printer column's jsonPath starts with "." (apiextensions validation,
// validateSimpleJSONPath), then its table convertor parses "{" + jsonPath + "}"
// with util/jsonpath and prints the first result (tableconvertor.go,
// results[0][0]). Supported here: fields (backslash escapes, any key
// characters but the terminators), 'quoted' bracket keys (reparsed as a dotted
// path, as client-go does), integer indexes (negative from the end), [*] and
// .* wildcards over lists, and filters [?(@.path op literal)] or [?(@.path)]
// with a string, integer, float or boolean literal. Anything else, and any
// path over the limits below, has no translation (""), so its column is left
// out: the input is never passed through as text.
//
// The CEL is evaluated by cel-go (the realtime Projector) and cel-js (the old
// list) alike, so it uses only what both support: has() on identifier
// selections only, `in` for other keys, size(), exists/filter, ternaries and
// right-nested && (cel-js evaluates every operand of a flat && chain once the
// first is true). It is total over missing fields, nulls and short lists:
// the first match, or null.

const MAX_PATH = 512;
const MAX_STEPS = 32;
const MAX_CEL = 4096;
const MAX_INDEX = 2 ** 31 - 1;

type Step =
  | {kind: "field"; key: string}
  | {kind: "index"; index: number}
  | {kind: "wildcard"}
  | {kind: "filter"; operand: Step[]; op: string; literal: string};

class Unsupported extends Error {}

function fail(): never {
  throw new Unsupported();
}

const TERMINATORS = new Set([" ", "\t", "\r", "\n", ".", ",", "[", "]", "$", "@", "{", "}"]);
const OPERATOR_CHARS = new Set(["!", "<", ">", "="]);
const OPERATORS = new Set(["==", "!=", "<", ">", "<=", ">="]);
// CEL keywords cannot follow a "."; the reserved words can, but cannot be a
// variable.
const KEYWORDS = new Set(["false", "in", "null", "true"]);
const RESERVED = new Set([
  "as", "break", "const", "continue", "else", "for", "function", "if", "import", "let",
  "loop", "package", "namespace", "return", "var", "void", "while",
]);

const cpLen = (s: string) => Array.from(s).length;

function isIdent(s: string): boolean {
  return /^[A-Za-z_][A-Za-z0-9_]*$/.test(s) && !KEYWORDS.has(s);
}

function isVariable(s: string): boolean {
  return isIdent(s) && !RESERVED.has(s);
}

function bounded(s: string): string {
  if (s.length > MAX_CEL && cpLen(s) > MAX_CEL) fail();
  return s;
}

/** Parses cs[i, end) as steps; multi allows wildcards and filters. */
function parseSteps(cs: string[], i: number, end: number, multi: boolean): Step[] {
  const steps: Step[] = [];
  while (i < end) {
    if (cs[i] === ".") {
      i++;
      if (cs[i] === ".") fail();
      let raw = "";
      let key = "";
      while (i < end && !TERMINATORS.has(cs[i])) {
        if (cs[i] === "\\") {
          if (i + 1 >= end) fail();
          raw += cs[i] + cs[i + 1];
          if (cs[i + 1] !== "\\") key += cs[i + 1];
          i += 2;
          continue;
        }
        raw += cs[i];
        key += cs[i];
        i++;
      }
      if (raw === "*") {
        if (!multi) fail();
        steps.push({kind: "wildcard"});
      } else {
        if (key === "") fail();
        steps.push({kind: "field", key});
      }
    } else if (cs[i] === "[" && cs[i + 1] === "?" && cs[i + 2] === "(") {
      if (!multi) fail();
      i = parseFilter(cs, i, end, steps);
    } else if (cs[i] === "[") {
      let j = i + 1;
      while (j < end && cs[j] !== "]" && cs[j] !== "\n") j++;
      if (j >= end || cs[j] !== "]") fail();
      const text = cs.slice(i + 1, j).join("");
      if (text === "*") {
        if (!multi) fail();
        steps.push({kind: "wildcard"});
      } else if (/^'[^']*'$/.test(text)) {
        const inner = Array.from("." + text.slice(1, -1));
        steps.push(...parseSteps(inner, 0, inner.length, multi));
      } else if (/^-?[0-9]+$/.test(text)) {
        const index = Number(text);
        if (Math.abs(index) > MAX_INDEX) fail();
        steps.push({kind: "index", index: index === 0 ? 0 : index});
      } else {
        fail();
      }
      i = j + 1;
    } else {
      fail();
    }
  }
  return steps;
}

/** Parses the filter at cs[i] ("[?(") into steps and returns the index after it. */
function parseFilter(cs: string[], i: number, end: number, steps: Step[]): number {
  // client-go's scan for the closing ")": quotes are tracked for one string only.
  let j = i + 3;
  let begin = false;
  let closed = false;
  let pair = "";
  for (;;) {
    if (j >= end || cs[j] === "\n") fail();
    const r = cs[j++];
    if (r === '"' || r === "'") {
      if (!begin) {
        begin = true;
        pair = r;
        continue;
      }
      if (cs[j - 2] !== "\\" && r === pair) closed = true;
    } else if (r === ")" && begin === closed) {
      break;
    }
  }
  if (cs[j] !== "]") fail();
  const body = cs.slice(i + 3, j - 1);
  // client-go splits the body with ^([^!<>=]+)([!<>=]+)(.+?)$.
  const k = body.findIndex((c) => OPERATOR_CHARS.has(c));
  let m = k;
  while (m >= 0 && m < body.length && OPERATOR_CHARS.has(body[m])) m++;
  // The regex backtracks to leave the right-hand side one character.
  if (m === body.length && m - k >= 2) m--;
  if (k > 0 && m < body.length) {
    const op = body.slice(k, m).join("");
    if (!OPERATORS.has(op)) fail();
    steps.push({kind: "filter", operand: parseOperand(body.slice(0, k)), op, literal: parseLiteral(trimSpaces(body.slice(m)).join(""))});
  } else {
    steps.push({kind: "filter", operand: parseOperand(body), op: "", literal: ""});
  }
  return j + 1;
}

function trimSpaces(cs: string[]): string[] {
  let a = 0;
  let b = cs.length;
  while (a < b && cs[a] === " ") a++;
  while (b > a && cs[b - 1] === " ") b--;
  return cs.slice(a, b);
}

function parseOperand(raw: string[]): Step[] {
  const cs = trimSpaces(raw);
  if (cs[0] !== "@") fail();
  return parseSteps(cs, 1, cs.length, false);
}

/** A filter literal as CEL text. */
function parseLiteral(s: string): string {
  if (s.length >= 2 && (s[0] === '"' || s[0] === "'") && s[s.length - 1] === s[0]) {
    const inner = s.slice(1, -1);
    if (inner.includes(s[0])) fail();
    return lit(inner);
  }
  if (s === "true" || s === "false") return s;
  if (/^[+-]?[0-9]+$/.test(s)) {
    const n = Number(s);
    if (!Number.isSafeInteger(n)) fail();
    return String(n);
  }
  const f = /^([+-]?)([0-9]+)\.([0-9]+)$/.exec(s);
  if (f) {
    return (f[1] === "-" ? "-" : "") + f[2].replace(/^0+(?=[0-9])/, "") + "." + f[3];
  }
  fail();
}

/** A CEL string literal both cel-go and cel-js read as s (cel-js does not unescape). */
function lit(s: string): string {
  for (const c of s) {
    const cp = c.codePointAt(0)!;
    if (c === "\\" || cp < 0x20 || (cp >= 0x7f && cp <= 0x9f)) fail();
  }
  if (!s.includes('"')) return `"${s}"`;
  if (!s.includes("'")) return `'${s}'`;
  return "(" + s.split('"').map((p) => `"${p}"`).join(` + '"' + `) + ")";
}

function sel(p: string, key: string): string {
  return bounded(isIdent(key) ? `${p}.${key}` : `${p}[${lit(key)}]`);
}

function elem(p: string, i: number): string {
  return bounded(i >= 0 ? `${p}[${i}]` : `${p}[size(${p}) - ${-i}]`);
}

function conj(terms: string[]): string {
  if (terms.length === 0) return "true";
  if (terms.length === 1) return terms[0];
  const rest = terms.length === 2 ? terms[1] : `(${conj(terms.slice(1))})`;
  return bounded(`${terms[0]} && ${rest}`);
}

class Generator {
  constructor(private prefix: string) {}

  private v(depth: number): string {
    return this.prefix + depth;
  }

  /** Terms that hold when steps from p (an expression; pure when only identifier selections) have a result. */
  has(p: string, pure: boolean, steps: Step[], depth: number): string[] {
    if (steps.length === 0) return [];
    const [s, ...rest] = steps;
    switch (s.kind) {
      case "field": {
        const present = pure && isIdent(s.key) ? [`has(${p}.${s.key})`] : [`${p} != null`, `${lit(s.key)} in ${p}`];
        return [...present, ...this.has(sel(p, s.key), pure && isIdent(s.key), rest, depth)];
      }
      case "index": {
        const size = s.index >= 0 ? `size(${p}) > ${s.index}` : `size(${p}) >= ${-s.index}`;
        return [`${p} != null`, size, ...this.has(elem(p, s.index), false, rest, depth)];
      }
      default: {
        const v = this.v(depth);
        const body = [...this.cond(s, v, depth), ...this.has(v, true, rest, depth + 1)];
        if (body.length === 0) return [`${p} != null`, `size(${p}) > 0`];
        return [`${p} != null`, bounded(`${p}.exists(${v}, ${conj(body)})`)];
      }
    }
  }

  /** The first result of steps from p, given that has() holds. */
  value(p: string, steps: Step[], depth: number): string {
    if (steps.length === 0) return p;
    const [s, ...rest] = steps;
    switch (s.kind) {
      case "field":
        return this.value(sel(p, s.key), rest, depth);
      case "index":
        return this.value(elem(p, s.index), rest, depth);
      default: {
        const v = this.v(depth);
        const body = [...this.cond(s, v, depth), ...this.has(v, true, rest, depth + 1)];
        const first = body.length === 0 ? `${p}[0]` : `${p}.filter(${v}, ${conj(body)})[0]`;
        return this.value(bounded(first), rest, depth + 1);
      }
    }
  }

  private cond(s: Step, v: string, depth: number): string[] {
    if (s.kind !== "filter") return [];
    const terms = this.has(v, true, s.operand, depth);
    if (s.op === "") return terms;
    return [...terms, `${this.value(v, s.operand, depth)} ${s.op} ${s.literal}`];
  }
}

function iterationPrefix(root: string): string {
  let prefix = "it";
  while (root.startsWith(prefix) && /^[0-9]+$/.test(root.slice(prefix.length))) prefix = "_" + prefix;
  return prefix;
}

function translate(jsonPath: string): string {
  const cs = Array.from(jsonPath);
  if (cs.length === 0 || cs.length > MAX_PATH) fail();
  let i = 0;
  if (cs[0] === "$") i++;
  if (cs[i] !== "." && !(i === 1 && cs[i] === "[")) fail();
  const steps = parseSteps(cs, i, cs.length, true);
  if (steps.length === 0 || steps.length > MAX_STEPS) fail();
  const [root, ...rest] = steps;
  if (root.kind !== "field" || !isVariable(root.key)) fail();
  if (rest.every((s) => s.kind === "field")) {
    return bounded(rest.reduce((p, s) => sel(p, (s as {key: string}).key), root.key));
  }
  const g = new Generator(iterationPrefix(root.key));
  return bounded(`${conj(g.has(root.key, true, rest, 0))} ? ${g.value(root.key, rest, 0)} : null`);
}

/**
 * A printer column's JSONPath as CEL that yields what kubectl get prints
 * (the first result, null for none), or "" when the path is outside the
 * supported dialect.
 */
export function jsonPathToCEL(jsonPath: string): string {
  // Discovery JSON may leave jsonPath out.
  if (!jsonPath) return "";
  try {
    return translate(jsonPath);
  } catch (e) {
    if (e instanceof Unsupported) return "";
    throw e;
  }
}

/**
 * A scale subresource's specReplicasPath as CEL. The API server reads it by
 * splitting at dots (apiextensions-apiserver splitReplicasPath), with no
 * escapes or brackets, so neither does this. "" when CEL cannot name the root.
 */
export function scaleReplicasPathToCEL(path: string): string {
  const [root, ...keys] = (path.startsWith(".") ? path.slice(1) : path).split(".");
  if (!isVariable(root)) return "";
  try {
    return keys.reduce(sel, root);
  } catch (e) {
    if (e instanceof Unsupported) return "";
    throw e;
  }
}
