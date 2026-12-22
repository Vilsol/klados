import type {Input} from "../model";

/** One input in one state, for the tests, the gallery and the conformance harness (T36). */
export interface InputFixture {
  id: string;
  input: Input;
}

type Fields = Omit<Input, "t" | "k" | "id">;
const fixture = (id: string, input: Fields): InputFixture => ({id, input: {t: "input", k: `form:${id}`, id, ...input}});
// The generated type of a value (any JSON) is an object.
const v = (value: unknown) => value as Input["value"];

export const MANY_OPTIONS = Array.from({length: 2000}, (_, i) => ({value: `option-${i}`, label: `Option ${i}`}));

export const INPUT_FIXTURES: InputFixture[] = [
  fixture("text", {
    type: "text",
    label: "Name",
    value: v("nightly-backup"),
    required: true,
    format: "dns1123Subdomain",
    help: "The name of the new object.",
  }),
  fixture("text-empty", {type: "text", label: "Description", placeholder: "What is it for?"}),
  fixture("text-disabled", {
    type: "text",
    label: "Class",
    value: v("standard"),
    disabled: true,
    disabledReason: "The class cannot change after creation.",
  }),
  fixture("text-error", {type: "text", label: "Host", value: v("taken.example.com"), error: "Another route uses this host."}),
  fixture("text-sensitive", {type: "text", label: "Password", sensitive: true, help: "Stored in a new Secret."}),
  fixture("textarea", {type: "textarea", label: "Reason", value: v("Moved to the new pool.\nSee the runbook."), rows: 3}),
  fixture("number", {type: "number", label: "Replicas", value: v(3), min: v(0) as Input["min"], integer: true, step: 1}),
  fixture("quantity", {type: "quantity", label: "Memory limit", value: v("512Mi"), unit: "bytes", min: v("64Mi") as Input["min"]}),
  fixture("quantity-cpu", {type: "quantity", label: "CPU request", value: v("250m"), unit: "cpu"}),
  fixture("duration", {type: "duration", label: "Keep for", value: v("720h"), help: "Older backups are deleted."}),
  fixture("datetime", {type: "datetime", label: "Run at", value: v("2026-12-24T18:30:00Z")}),
  fixture("datetime-date", {type: "datetime", label: "Expires on", value: v("2027-03-01T00:00:00Z"), dateOnly: true}),
  fixture("select", {
    type: "select",
    label: "Issuer",
    value: v("letsencrypt"),
    options: [
      {value: "letsencrypt", label: "Let's Encrypt", description: "ClusterIssuer"},
      {value: "internal", label: "Internal CA", description: "Issuer in shop"},
    ],
  }),
  fixture("select-pending", {type: "select", label: "Solver", state: "pending", disabled: true}),
  fixture("select-gone", {type: "select", label: "Storage class", value: v("premium"), options: [{value: "standard"}, {value: "fast"}]}),
  fixture("select-radio", {
    type: "select",
    label: "What to back up",
    value: v("ns"),
    style: "radio",
    options: [
      {value: "all", label: "Whole cluster"},
      {value: "ns", label: "Some namespaces", description: "Choose them below."},
    ],
  }),
  fixture("select-segmented", {
    type: "select",
    label: "Protocol",
    value: v("TCP"),
    style: "segmented",
    options: [{value: "TCP"}, {value: "UDP"}, {value: "SCTP"}],
  }),
  fixture("select-many", {type: "select", label: "Chart version", value: v("option-1500"), options: MANY_OPTIONS}),
  fixture("multi", {
    type: "multiSelect",
    label: "Verbs",
    value: v(["get", "list"]),
    options: ["get", "list", "watch", "create", "update", "delete"].map((value) => ({value})),
  }),
  fixture("multi-checkboxes", {
    type: "multiSelect",
    label: "Effects",
    value: v(["NoSchedule"]),
    style: "checkboxes",
    options: ["NoSchedule", "PreferNoSchedule", "NoExecute"].map((value) => ({value})),
  }),
  fixture("toggle", {type: "toggle", label: "Snapshot volumes", value: v(true), help: "Needs a snapshot class."}),
  fixture("toggle-checkbox", {type: "toggle", label: "Delete the claim too", style: "checkbox"}),
  fixture("toggle-disabled", {
    type: "toggle",
    label: "Wait for ready",
    value: v(true),
    disabled: true,
    disabledReason: "This chart has no readiness checks.",
  }),
  fixture("resource", {
    type: "resourcePicker",
    label: "Certificate",
    gvr: "cert-manager.io.v1.certificates",
    value: v({gvr: "cert-manager.io.v1.certificates", namespace: "shop", name: "web-tls"}),
    view: {context: "k0123456789", gvr: "cert-manager.io.v1.certificates"},
  }),
  fixture("resource-multi", {
    type: "resourcePicker",
    label: "Nodes",
    gvr: "core.v1.nodes",
    multi: true,
    view: {context: "k0123456789", gvr: "core.v1.nodes"},
    placeholder: "Choose nodes…",
  }),
  fixture("namespace", {type: "namespacePicker", label: "Namespace", value: v("shop"), required: true}),
  fixture("namespaces", {type: "namespacePicker", label: "Namespaces", multi: true, value: v(["shop", "payments", "web", "kube-system"])}),
  fixture("pairs", {
    type: "keyValue",
    label: "Labels",
    value: v({"app.kubernetes.io/name": "shop", tier: "web"}),
    keyFormat: "labelKey",
    valueFormat: "labelValue",
  }),
  fixture("list", {
    type: "stringList",
    label: "Hosts",
    value: v(["shop.example.com", "www.shop.example.com"]),
    itemFormat: "dns1123Subdomain",
  }),
  fixture("code", {
    type: "code",
    label: "Values",
    language: "yaml",
    value: v('replicas: 3\nimage:\n  # pinned\n  tag: "1.27"\nenabled: true\n'),
  }),
  fixture("file", {type: "file", label: "CA bundle", accept: [".pem", ".crt"], help: "PEM, at most 1 MiB."}),
  fixture("error-state", {
    type: "select",
    label: "Region",
    state: "error",
    error: "ui/form.yaml:12:9: no such overload",
    disabled: true,
  } as Fields),
  fixture("unknown", {type: "slider" as Input["type"], label: "Weight", value: v(40)}),
];
