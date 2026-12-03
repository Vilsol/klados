import {describe, expect, it, vi} from "vitest";
import {parse} from "cel-js";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  GetDescriptors: vi.fn().mockResolvedValue([]),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({
  GetPluginDescriptors: vi.fn().mockResolvedValue([]),
}));
vi.mock("../loaded.svelte", () => ({
  setRegistryLoaded: vi.fn(),
  registryLoaded: vi.fn().mockReturnValue(true),
}));

import {jsonPathToCEL, scaleReplicasPathToCEL} from "../jsonpath";
import {evalExpr} from "../index";

const READY =
  'has(status.conditions) && (status.conditions != null && status.conditions.exists(it0, has(it0.type) && (it0.type == "Ready" && has(it0.status)))) ' +
  '? status.conditions.filter(it0, has(it0.type) && (it0.type == "Ready" && has(it0.status)))[0].status : null';

describe("jsonPathToCEL", () => {
  it.each([
    [".spec.replicas", "spec.replicas"],
    ["$.metadata.name", "metadata.name"],
    [".status.loadBalancer.ingress", "status.loadBalancer.ingress"],
    [".status.last-seen", 'status["last-seen"]'],
    [".metadata.labels.app\\.kubernetes\\.io/name", 'metadata.labels["app.kubernetes.io/name"]'],
    [".metadata.labels['app\\.kubernetes\\.io/name']", 'metadata.labels["app.kubernetes.io/name"]'],
    // kubectl reparses a quoted key as a dotted path, so its dots split it.
    [".metadata.labels['app.kubernetes.io/name']", 'metadata.labels.app.kubernetes["io/name"]'],
    [".metadata.annotations['example/foo']", 'metadata.annotations["example/foo"]'],
    [".spec.true", 'spec["true"]'],
    [".spec.namespace", "spec.namespace"],
    [".spec.it's", `spec["it's"]`],
    ['.spec.say"hi"', `spec['say"hi"']`],
    ['.spec.it\'s"', `spec[("it's" + '"' + "")]`],
    [".spec.\\*", 'spec["*"]'],
    // kubectl drops every backslash, an escaped one too.
    [".spec.a\\\\b", "spec.ab"],
    [".spec.x)||(true", 'spec["x)||(true"]'],
    [".spec.名前", 'spec["名前"]'],
    ['.status.conditions[?(@.type=="Ready")].status', READY],
    [`.status.conditions[?( @.type == 'Ready' )].status`, READY],
    [
      ".status.addresses[0].address",
      'has(status.addresses) && (status.addresses != null && (size(status.addresses) > 0 && (status.addresses[0] != null && "address" in status.addresses[0]))) ? status.addresses[0].address : null',
    ],
    [
      ".status.items[-1]",
      "has(status.items) && (status.items != null && size(status.items) >= 1) ? status.items[size(status.items) - 1] : null",
    ],
    [".spec.items[*]", "has(spec.items) && (spec.items != null && size(spec.items) > 0) ? spec.items[0] : null"],
    [".spec.items.*", "has(spec.items) && (spec.items != null && size(spec.items) > 0) ? spec.items[0] : null"],
    [
      ".spec.items[*].name",
      "has(spec.items) && (spec.items != null && spec.items.exists(it0, has(it0.name))) ? spec.items.filter(it0, has(it0.name))[0].name : null",
    ],
    [
      ".it0.items[*].name",
      "has(it0.items) && (it0.items != null && it0.items.exists(_it0, has(_it0.name))) ? it0.items.filter(_it0, has(_it0.name))[0].name : null",
    ],
    [
      ".spec.nums[?(@>=-1.50)]",
      "has(spec.nums) && (spec.nums != null && spec.nums.exists(it0, it0 >= -1.50)) ? spec.nums.filter(it0, it0 >= -1.50)[0] : null",
    ],
    [
      ".spec.l[?(@.on!=true)].n",
      "has(spec.l) && (spec.l != null && spec.l.exists(it0, has(it0.on) && (it0.on != true && has(it0.n)))) ? spec.l.filter(it0, has(it0.on) && (it0.on != true && has(it0.n)))[0].n : null",
    ],
    [
      ".spec.l[?(@.a-b)].n",
      'has(spec.l) && (spec.l != null && spec.l.exists(it0, it0 != null && ("a-b" in it0 && has(it0.n)))) ? spec.l.filter(it0, it0 != null && ("a-b" in it0 && has(it0.n)))[0].n : null',
    ],
  ])("%s", (path, want) => {
    expect(jsonPathToCEL(path)).toBe(want);
  });

  it.each([
    ["empty", ""],
    ["the root alone", "."],
    ["a dollar alone", "$"],
    ["no leading dot", "spec.noDot"],
    ["a template", "{.spec.braced}"],
    ["a top-level key CEL cannot name", ".last-seen"],
    ["a keyword top-level key", ".in.x"],
    ["a reserved top-level key", ".namespace.x"],
    ["an empty key", ".spec['']"],
    ["a trailing dot", ".spec."],
    ["recursive descent", ".status..type"],
    ["a slice", ".status.conditions[0:2].status"],
    ["a union", ".status.conditions[0,1].status"],
    ["a double-quoted key", '.status["last-seen"]'],
    ["a space", ".spec.x y"],
    ["a tab", ".spec.x\ty"],
    ["a dollar mid-path", ".spec.$.x"],
    ["an at mid-path", ".spec.@.x"],
    ["a trailing backslash", ".spec.a\\"],
    ["a control character", ".spec.a\u0001b"],
    ["an unterminated index", ".spec.a[0"],
    ["an index out of range", ".spec.a[2147483648]"],
    ["a plus-signed index", ".spec.a[+1]"],
    ["a filter on the right-hand path", "[?(@.a==@.b)]"],
    ["a filter comparing paths", ".spec.l[?(@.a==@.b)]"],
    ["a filter without @", '.spec.l[?(.a=="x")]'],
    ["a filter with $", '.spec.l[?($.a=="x")]'],
    ["a filter with an unknown operator", '.spec.l[?(@.a=~"x")]'],
    ["a filter with a single =", '.spec.l[?(@.a="x")]'],
    ["a filter with null", ".spec.l[?(@.a==null)]"],
    ["a filter with an escaped quote", '.spec.l[?(@.a=="x\\"y")]'],
    ["a filter with a backslash", '.spec.l[?(@.a=="x\\\\")]'],
    ["a filter with a wildcard operand", '.spec.l[?(@.a[*]=="x")]'],
    ["a nested filter", '.spec.l[?(@.m[?(@.t=="x")].v=="y")]'],
    ["an unterminated filter", '.spec.l[?(@.a=="x"]'],
    ["a filter missing its bracket", '.spec.l[?(@.a=="x")'],
    ["a quote in a filter's key", '.spec.l[?(@.it\'s=="x")]'],
    ["an unsafe integer literal", ".spec.l[?(@.a==9007199254740992)]"],
    ["a malformed number", ".spec.l[?(@.a==1.2.3)]"],
    ["CEL text", ".spec.n.all(a, spec.n.all(b, a + b >= 0))"],
    ["a path over the length limit", ".spec." + "a".repeat(600)],
    ["more than 32 steps", "." + Array.from({length: 33}, (_, i) => `k${i}`).join(".")],
    ["CEL over the size limit", ".spec.a" + "[-1]".repeat(12)],
  ])("leaves out %s", (_, path) => {
    expect(jsonPathToCEL(path)).toBe("");
  });

  it("emits only expressions cel-js parses", () => {
    const paths = [
      '.status.conditions[?(@.type=="Ready")].status',
      ".status.addresses[0].address",
      ".status.items[-2].x",
      '.spec.it\'s"',
      ".spec.a[*].b[*].c",
      ".spec.l[?(@.a-b)].n",
      '.spec.l[?(@.n<3)].m[?(@.k=="v")].x',
    ];
    for (const p of paths) {
      const expr = jsonPathToCEL(p);
      expect(expr, p).not.toBe("");
      expect(parse(expr).isSuccess, expr).toBe(true);
    }
  });
});

// What kubectl get prints for each path (the API server's table convertor
// takes the first JSONPath result, client-go util/jsonpath): checked against
// client-go by internal/resource/jsonpath's tests over the same cases in the
// golden fixture.
describe("generated expressions on the old list (cel-js)", () => {
  const obj = {
    metadata: {labels: {"app.kubernetes.io/name": "flat", app: {kubernetes: {"io/name": "nested"}}}},
    spec: {
      "x)||(true": "inj",
      "it's\"": "quoted",
      items: [{id: 1}, {name: "second"}, {name: "third"}],
      ints: [5, -2, 3],
      floats: [0.5, 2.5],
      l: [{on: true, n: "a"}, {on: false}, {on: false, n: "c"}, {n: "d"}],
      deep: [[{v: "inner"}]],
    },
    status: {
      "last-seen": "yesterday",
      conditions: [
        {type: "Synced", status: "True"},
        {status: "Unknown"},
        {type: "Ready", status: "False"},
        {type: "Ready", status: "True"},
      ],
      addresses: [{address: "10.0.0.1"}],
      empty: [],
      nil: null,
    },
    summary: {"pass-count": 3, list: ["a", "b"]},
  };

  it.each([
    [".status.last-seen", "yesterday"],
    [".metadata.labels.app\\.kubernetes\\.io/name", "flat"],
    [".metadata.labels['app.kubernetes.io/name']", "nested"],
    ['.status.conditions[?(@.type=="Ready")].status', "False"],
    ['.status.conditions[?(@.type!="Ready")].status', "True"],
    [".status.conditions[?(@.type)].status", "True"],
    [".status.conditions[?(@)].status", "True"],
    ['.status.conditions[?(@.type=="Missing")].status', ""],
    [".status.conditions[-1].status", "True"],
    [".status.conditions[-5].status", ""],
    [".status.conditions[4].status", ""],
    [".status.addresses[0].address", "10.0.0.1"],
    [".status.empty[0]", ""],
    [".status.empty[*]", ""],
    [".status.nil[0]", ""],
    [".status.nil[*].x", ""],
    [".status.missing[0].x", ""],
    [".spec.items[*].name", "second"],
    [".spec.items[1].name", "second"],
    [".spec.ints[?(@<0)]", -2],
    [".spec.floats[?(@>=1.5)]", 2.5],
    [".spec.l[?(@.on==false)].n", "c"],
    [".spec.l[?(@.n)].n", "a"],
    [".spec.deep[0][0].v", "inner"],
    [".spec.deep[*][*].v", "inner"],
    [".spec.x)||(true", "inj"],
    ['.spec.it\'s"', "quoted"],
    [".summary.pass-count", 3],
    [".summary.list[1]", "b"],
  ])("%s", (path, want) => {
    const expr = jsonPathToCEL(path);
    expect(expr, path).not.toBe("");
    expect(evalExpr(expr, obj)).toEqual(want);
  });
});

describe("scaleReplicasPathToCEL", () => {
  it.each([
    [".spec.replicas", "spec.replicas"],
    [".spec.size", "spec.size"],
    // The API server reads scale paths with a plain split at dots.
    [".spec.shards[0].replicas", 'spec["shards[0]"].replicas'],
    [".spec.replica-count", 'spec["replica-count"]'],
    ["spec.replicas", "spec.replicas"],
    ["", ""],
    [".", ""],
    [".spec\\x.replicas", ""],
    ["$.spec.replicas", ""],
  ])("%s", (path, want) => {
    expect(scaleReplicasPathToCEL(path)).toBe(want);
  });
});
