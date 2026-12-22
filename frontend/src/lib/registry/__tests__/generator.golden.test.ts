// Writes (`mise run generate:crd-golden`, vitest -u) or checks the
// fixture the Go port of the generator is tested against
// (internal/resource/discovery_descriptor_test.go): for each discovery
// entry, the descriptor generator.ts builds and the column ids the list
// asks the server for (ViewColumns).
import {beforeEach, describe, expect, it, vi} from "vitest";
import type {APIResource} from "$api/github.com/Vilsol/klados/internal/cluster/index.js";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  GetDescriptors: vi.fn().mockResolvedValue([]),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({
  GetPluginDescriptors: vi.fn().mockResolvedValue([]),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetColumnPrefs: vi.fn().mockResolvedValue(null),
  GetCompactRows: vi.fn().mockResolvedValue(false),
  SetColumnPrefs: vi.fn(),
  DeleteColumnPrefs: vi.fn(),
  SetCompactRows: vi.fn(),
}));
vi.mock("../../plugins/slots.svelte.js", () => ({
  slotRegistry: {getListColumns: () => [], getTemplates: () => []},
}));
vi.mock("../loaded.svelte", () => ({
  setRegistryLoaded: vi.fn(),
  registryLoaded: vi.fn().mockReturnValue(true),
}));

import {generateDescriptor} from "../generator";
import {jsonPathToCEL, scaleReplicasPathToCEL} from "../jsonpath";
import {descriptorRegistry} from "../index";
import {columnId, ViewColumns} from "../../realtime/view-columns.svelte";

const FIXTURE = "../../../../../internal/resource/testdata/discovery_descriptors.json";

const pc = (name: string, jsonPath: string, type = "string", priority = 0) => ({name, type, jsonPath, priority});

// Discovery entries as the server sends them (cluster.APIResource JSON).
const CASES: {name: string; input: Record<string, unknown>}[] = [
  {
    name: "cert-manager certificate",
    input: {
      gvr: "cert-manager.io.v1.certificates",
      kind: "Certificate",
      namespaced: true,
      subresources: {scale: false, status: true},
      printerColumns: [
        pc("Ready", '.status.conditions[?(@.type=="Ready")].status'),
        pc("Secret", ".spec.secretName"),
        pc("Issuer", ".spec.issuerRef.name", "string", 1),
        pc("Status", '.status.conditions[?(@.type=="Ready")].message', "string", 1),
        pc("Age", ".metadata.creationTimestamp", "date"),
      ],
    },
  },
  {
    name: "every printer column type",
    input: {
      gvr: "example.com.v1.widgets",
      kind: "Widget",
      namespaced: true,
      subresources: {scale: false, status: false},
      printerColumns: [
        pc("Count", ".status.count", "integer"),
        pc("Ratio", ".status.ratio", "number"),
        pc("Enabled", ".spec.enabled", "boolean"),
        pc("Started", ".status.startTime", "date"),
        pc("Text", ".spec.text", "string"),
        pc("Odd", ".spec.odd", "gibberish"),
        pc("Hidden", ".spec.hidden", "integer", 2),
      ],
    },
  },
  {
    name: "jsonpath shapes",
    input: {
      gvr: "example.com.v1alpha1.gadgets",
      kind: "Gadget",
      namespaced: true,
      subresources: {scale: false, status: false},
      printerColumns: [
        pc("Dollar", "$.spec.dollar"),
        pc("NoDot", "spec.noDot"),
        pc("Deep", ".status.loadBalancer.ingress"),
        pc("Index", ".status.conditions[0].type"),
        pc("Wildcard", ".spec.items[*].name"),
        pc("Filter", '.status.conditions[?(@.type=="Ready")].status'),
        pc("Quoted", ".metadata.labels['app.kubernetes.io/name']"),
        pc("Escaped", ".metadata.labels.app\\.kubernetes\\.io/name"),
        pc("Hyphen", ".status.last-seen"),
        pc("Braces", "{.spec.braced}"),
        pc("Empty", ""),
        pc("Root", "."),
        pc("Comprehension", ".spec.n.all(a, spec.n.all(b, spec.n.all(c, a + b + c >= 0)))", "integer"),
        pc("Last", ".status.conditions[-1].type"),
        pc("Exists", ".status.conditions[?(@.reason)].reason"),
        pc("Any", ".spec.items.*.name"),
        pc("Number", ".status.nums[?(@>=1.5)]", "number"),
        pc("Unicode", ".status.名前"),
        pc("Slice", ".status.conditions[0:2].type"),
        pc("Recursive", ".status..type"),
      ],
    },
  },
  {
    name: "printer column types and formats",
    input: {
      gvr: "example.com.v1.formats",
      kind: "Format",
      namespaced: true,
      subresources: {scale: false, status: false},
      printerColumns: [
        {...pc("Int32", ".spec.a", "integer"), format: "int32"},
        {...pc("Int64", ".spec.b", "integer"), format: "int64"},
        {...pc("Float", ".spec.c", "number"), format: "float"},
        {...pc("Double", ".spec.d", "number"), format: "double"},
        {...pc("Byte", ".spec.e", "string"), format: "byte"},
        {...pc("Password", ".spec.f", "string"), format: "password"},
        {...pc("DateTime", ".status.g", "date"), format: "date-time"},
        {...pc("Date", ".status.h", "date"), format: "date"},
        {...pc("Flag", ".status.i", "boolean"), format: "int32"},
        {...pc("Named", ".spec.j", "string"), format: "name"},
      ],
    },
  },
  {
    name: "adversarial printer columns",
    input: {
      gvr: "example.com.v1.adversaries",
      kind: "Adversary",
      namespaced: true,
      subresources: {scale: false, status: false},
      printerColumns: [
        pc("Quotes", `.spec.it's"x"`),
        pc("Parens", ".spec.x)||(true"),
        pc("Call", '.spec.x"]) || size(spec) > 0 || (["'),
        pc("Backslash", String.raw`.spec.l[?(@.a=="a\\b")].b`),
        pc("Escaped quote", String.raw`.spec.l[?(@.a=="x\"y")].b`),
        pc("Long", ".spec." + "a".repeat(600)),
        pc("Steps", "." + Array.from({length: 33}, (_, i) => `k${i}`).join(".")),
        pc("Blowup", ".spec.a" + "[-1]".repeat(12)),
        pc("Nested filter", '.spec.l[?(@.m[?(@.t=="x")].v=="y")].n'),
        pc("Deep", ".spec.a[*].b[*].c[*].d[*].e"),
        pc("Costly", ".spec.n[*].m[*].x", "integer"),
        pc("Unicode", '.spec.l[?(@.名前=="値")].ζ'),
      ],
    },
  },
  {
    name: "missing printer column fields",
    input: {
      gvr: "example.com.v1.sparse",
      kind: "Sparse",
      namespaced: true,
      subresources: {scale: false, status: false},
      printerColumns: [{name: "NoType", jsonPath: ".spec.a"}, {name: "NoPath"}, {name: "NoPriority", type: "integer", jsonPath: ".spec.b"}],
    },
  },
  {
    name: "duplicate and reserved names",
    input: {
      gvr: "example.com.v1.dups",
      kind: "Dup",
      namespaced: true,
      subresources: {scale: false, status: false},
      printerColumns: [
        pc("Name", ".spec.name"),
        pc("Namespace", ".spec.namespace"),
        pc("Size", ".spec.size", "integer"),
        pc("Size", ".spec.otherSize", "integer"),
        pc("Age", ".status.age", "date"),
        pc("Unknown", ".spec.unknown[0]"),
        pc("Unknown", ".spec.unknown"),
      ],
    },
  },
  {
    name: "cluster-scoped without printer columns",
    input: {
      gvr: "example.com.v1.clusterwidgets",
      kind: "ClusterWidget",
      namespaced: false,
      subresources: {scale: false, status: false},
    },
  },
  {
    name: "cluster-scoped date column before Age",
    input: {
      gvr: "example.com.v1beta1.clustergadgets",
      kind: "ClusterGadget",
      namespaced: false,
      subresources: {scale: false, status: true},
      printerColumns: [pc("Last Seen", ".status.lastSeen", "date"), pc("Phase", ".status.phase")],
    },
  },
  {
    name: "scale subresource with the default path",
    input: {
      gvr: "example.com.v1.scalers",
      kind: "Scaler",
      namespaced: true,
      subresources: {scale: true, status: true},
    },
  },
  {
    name: "scale subresource with a custom path",
    input: {
      gvr: "example.com.v1.sizers",
      kind: "Sizer",
      namespaced: true,
      subresources: {scale: true, status: false},
      scaleSpec: {specReplicasPath: ".spec.size", statusReplicasPath: ".status.size"},
      printerColumns: [pc("Desired", ".spec.size", "integer")],
    },
  },
  {
    name: "scale subresource with an untranslatable path",
    input: {
      gvr: "example.com.v1.arrayscalers",
      kind: "ArrayScaler",
      namespaced: true,
      subresources: {scale: true, status: false},
      scaleSpec: {specReplicasPath: ".spec.shards[0].replicas", statusReplicasPath: ".status.replicas"},
    },
  },
  {
    name: "scale subresource with an empty path",
    input: {
      gvr: "example.com.v1.emptyscalers",
      kind: "EmptyScaler",
      namespaced: true,
      subresources: {scale: true, status: false},
      scaleSpec: {specReplicasPath: "", statusReplicasPath: ""},
    },
  },
  {
    name: "scale subresource with a hyphenated path",
    input: {
      gvr: "example.com.v1.hyphenscalers",
      kind: "HyphenScaler",
      namespaced: true,
      subresources: {scale: true, status: false},
      scaleSpec: {specReplicasPath: ".spec.replica-count", statusReplicasPath: ".status.replica-count"},
    },
  },
  {
    name: "scale subresource with a Replicas printer column",
    input: {
      gvr: "example.com.v1.replicators",
      kind: "Replicator",
      namespaced: true,
      subresources: {scale: true, status: false},
      scaleSpec: {specReplicasPath: ".spec.replicas", statusReplicasPath: ".status.replicas"},
      printerColumns: [pc("Replicas", ".status.readyReplicas", "integer")],
    },
  },
  {
    name: "core group kind with scale",
    input: {
      gvr: "core.v1.replicationcontrollers",
      kind: "ReplicationController",
      namespaced: true,
      subresources: {scale: true, status: true},
    },
  },
];

// Every JSONPath the two generators must translate alike (internal/resource/
// jsonpath's tests compare the Go output, compile each expression in the
// Projector and check its value on each of OBJECTS against client-go's
// util/jsonpath, which is what kubectl get prints).
const PATHS = [
  ...CASES.flatMap((c) => ((c.input.printerColumns ?? []) as {jsonPath?: string}[]).map((p) => p.jsonPath ?? "")),
  ".spec.replicas",
  "$.metadata.name",
  ".metadata.name",
  ".metadata.labels.app\\.kubernetes\\.io/name",
  ".metadata.labels['app\\.kubernetes\\.io/name']",
  ".metadata.labels['app.kubernetes.io/name']",
  ".metadata.annotations['example/foo']",
  "$['metadata'].name",
  ".spec.true",
  ".spec.a\\\\b",
  ".spec.\\*",
  ".spec.it's\"",
  ".status.last-seen",
  ".status.conditions[?(@.type==\"Ready\")].status",
  ".status.conditions[?( @.type == 'Ready' )].status",
  ".status.conditions[?(@.type!=\"Ready\")].status",
  ".status.conditions[?(@.type)].status",
  ".status.conditions[?(@)].status",
  ".status.conditions[?(@.type==\"Missing\")].status",
  ".status.conditions[?(@.type==\"Re)ady\")].status",
  ".status.conditions[0].type",
  ".status.conditions[3].status",
  ".status.conditions[4].status",
  ".status.conditions[-1].status",
  ".status.conditions[-5].status",
  ".status.conditions[*].type",
  ".status.addresses[0].address",
  ".status.empty[0]",
  ".status.empty[*]",
  ".status.nil[0]",
  ".status.nil[*].x",
  ".status.missing[0].x",
  ".spec.items[*].name",
  ".spec.items[1].name",
  ".spec.items[*]",
  ".spec.ints[?(@<0)]",
  ".spec.ints[?(@==3)]",
  ".spec.ints[?(@>+4)]",
  ".spec.floats[?(@>=1.5)]",
  ".spec.floats[?(@<=00.50)]",
  ".spec.l[?(@.on==false)].n",
  ".spec.l[?(@.on!=true)].n",
  ".spec.l[?(@.n)].n",
  ".spec.l[?(@.a-b)].n",
  ".spec.l[?(@.k[0]=='x')].n",
  ".spec.deep[0][0].v",
  ".spec.deep[*][*].v",
  ".spec.deep[-1][-1]",
  ".status.items[-2].x",
  ".spec.a[*].b[*].c",
  ".spec.l[?(@.n<3)].m[?(@.k==\"v\")].x",
  ".summary.pass-count",
  ".summary.list[1]",
  ".it0.items[*].name",
  ".spec.l[?(@.a==)]",
  ".spec.l[?(@.a=)]",
  ".spec.l[?(@.a==@.b)]",
  ".spec.l[?(.a==\"x\")]",
  ".spec.l[?(@.a==null)]",
  ".spec.l[?(@.a==9007199254740992)]",
  ".spec.l[?(@.a==1.2.3)]",
  ".spec.l[?(@.a=~\"x\")]",
  ".spec.l[?(@.a[*]==\"x\")]",
  ".spec.a[2147483648]",
  ".spec.a[+1]",
  ".spec.a[0,1]",
  ".spec[\"a\"]",
  ".spec.x y",
  ".spec.x\ty",
  ".spec.$.x",
  ".spec.@.x",
  ".spec['']",
  ".spec.",
  ".spec.a\\",
  ".spec.a\u0001b",
  ".last-seen",
  ".in.x",
  ".namespace.x",
  "spec.noDot",
  "$",
];

// Objects every translated PATHS entry is evaluated on.
const OBJECTS: Record<string, Record<string, unknown>> = {
  full: {
    metadata: {name: "w", labels: {"app.kubernetes.io/name": "flat", app: {kubernetes: {"io/name": "nested"}}}, annotations: {"example/foo": "bar"}},
    spec: {
      replicas: 3,
      true: "t",
      ab: "ab",
      "*": "star",
      "it's\"": "quoted",
      "x)||(true": "inj",
      items: [{id: 1}, {name: "second"}, {name: "third"}],
      ints: [5, -2, 3],
      floats: [0.5, 2.5],
      l: [{on: true, n: "a", k: ["y"]}, {on: false, "a-b": 1}, {on: false, n: "c", "a-b": 2, k: ["x"]}, {n: "d"}],
      deep: [[{v: "inner"}], [1, 2]],
      a: [{b: [{c: [{d: [{e: "deep"}]}]}]}],
      n: [{m: [{y: 1}]}],
    },
    status: {
      "last-seen": "yesterday",
      名前: "名",
      conditions: [
        {type: "Synced", status: "True"},
        {status: "Unknown", reason: "NoType"},
        {type: "Ready", status: "False", reason: "Waiting"},
        {type: "Ready", status: "True"},
      ],
      addresses: [{address: "10.0.0.1"}],
      empty: [],
      nil: null,
      nums: [0.5, 1.5, 2.5],
    },
    summary: {"pass-count": 3, list: ["a", "b"]},
    it0: {items: [{name: "it"}]},
  },
  sparse: {
    metadata: {name: "s", labels: {}},
    spec: {items: [], l: [{}, {n: null}], deep: [[]], a: [{b: null}]},
    status: {conditions: null, addresses: [{}], nil: null},
  },
  short: {
    metadata: {name: "t"},
    spec: {items: [{name: null}, {id: 2}], ints: [1], floats: [], l: [{on: false}], deep: [[{w: 1}]]},
    status: {conditions: [{type: "Ready"}], addresses: [], empty: [null]},
    summary: {list: ["only"]},
  },
  nested: {
    spec: {
      a: [{b: [{c: [{d: [{e: "first"}]}]}, {c: [{d: [{e: "second"}]}]}]}, {b: [{c: [{d: [{e: "third"}]}]}]}],
      l: [
        {n: 5, m: [{k: "v", x: "too big"}]},
        {n: 1, m: [{k: "w", x: "other key"}, {k: "v", x: "hit"}]},
        {n: 2, m: [{k: "v", x: "later hit"}]},
      ],
    },
    status: {items: [{x: "first"}, {x: "second"}, {x: "third"}]},
  },
  // Values of the wrong type under every step kind: lists and scalars where a
  // field is read, maps and scalars where an index, wildcard or filter is.
  // kubectl prints nothing for these.
  mistyped: {
    metadata: {name: "m", labels: ["app"], annotations: "flat"},
    spec: {
      replicas: {n: 1},
      items: 7,
      ints: {a: 1},
      floats: "1.5",
      l: ["x", 3, [1]],
      deep: ["flat", {v: 1}],
      a: {b: "c"},
      n: "str",
    },
    status: {
      "last-seen": {a: 1},
      名前: 5,
      loadBalancer: [{ingress: "x"}],
      conditions: {type: "Ready", status: "True"},
      addresses: "10.0.0.1",
      empty: {},
      nil: 5,
      items: [1, "two", {x: "third"}],
      nums: ["a", 1.5],
    },
    summary: ["pass-count"],
    it0: "x",
  },
  scalars: {metadata: "m", spec: 3, status: [{conditions: []}], summary: true, it0: 1.5},
};

function translations() {
  return [...new Set(PATHS)].map((jsonPath) => ({jsonPath, expr: jsonPathToCEL(jsonPath)}));
}

const SCALE_PATHS = [".spec.replicas", ".spec.size", ".spec.shards[0].replicas", ".spec.replica-count", "spec.replicas", "", ".", "$.spec.replicas", ".spec.a\\b", ".spec..replicas"];

function normalize(r: APIResource) {
  const d = generateDescriptor(r);
  return {
    group: d.group,
    version: d.version,
    resource: d.resource,
    kind: d.kind,
    clusterScoped: d.clusterScoped ?? false,
    columns: d.columns.map((c) => ({id: columnId(c), name: c.name, expr: c.expr, renderType: c.renderType, hidden: c.hidden ?? false})),
    overviewFields: (d.overviewFields ?? []).map((f) => ({label: f.label, expr: f.expr, renderType: f.renderType})),
    detailPanels: d.detailPanels ?? [],
    actions: (d.actions ?? []).map((a) => ({name: a.name, label: a.label})),
  };
}

async function build() {
  const cases = [];
  for (const c of CASES) {
    const r = c.input as unknown as APIResource;
    descriptorRegistry.updateDiscovery([r]);
    const cols = new ViewColumns();
    await cols.load(r.gvr);
    cases.push({
      name: c.name,
      input: c.input,
      descriptor: normalize(r),
      viewColumnIds: cols.all.map((e) => e.col.id),
      defaultSort: cols.sort?.columnId ?? "",
    });
  }
  return {
    generatedBy: "frontend/src/lib/registry/__tests__/generator.golden.test.ts; regenerate with `mise run generate:crd-golden`",
    cases,
    objects: OBJECTS,
    jsonPaths: translations(),
    scalePaths: SCALE_PATHS.map((path) => ({path, expr: scaleReplicasPathToCEL(path)})),
  };
}

describe("generator golden fixture", () => {
  beforeEach(() => {
    (descriptorRegistry as unknown as {descriptors: Map<string, unknown>}).descriptors = new Map();
  });

  it("matches what generator.ts and ViewColumns produce", async () => {
    await expect(JSON.stringify(await build(), null, 2) + "\n").toMatchFileSnapshot(FIXTURE);
  });
});
