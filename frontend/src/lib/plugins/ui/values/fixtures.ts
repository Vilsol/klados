import type {State, Value} from "../model";

// Every value type in its normal forms and in every state the model can put
// it in (PLUGIN_UI.md 4.2): what the value tests, the gallery and the
// conformance harness (T36) draw. Times are relative to FIXTURE_NOW.

export const FIXTURE_NOW = Date.parse("2026-12-01T12:00:00Z");

export interface ValueFixture {
  id: string;
  value: Value;
  /** The accessible name a bar or chart takes from its field label. */
  name?: string;
  /** Points a parent supplies to a usage sparkline. */
  points?: number[];
}

const NORMAL: ValueFixture[] = [
  {id: "text", value: {t: "text", text: "nginx"}},
  {id: "text-mono", value: {t: "text", text: "registry.example.com/team/app@sha256:0f3c", mono: true}},
  {id: "text-tone", value: {t: "text", text: "Degraded", tone: "warn"}},
  {id: "text-wrap", value: {t: "text", text: "A long message that wraps\nover two lines", maxLines: 0}},
  {id: "text-clamp", value: {t: "text", text: "One. Two. Three. Four. Five. Six.", maxLines: 2}},
  {id: "text-tooltip", value: {t: "text", text: "10.0.0.12", tooltip: "Pod IP"}},
  {id: "text-click", value: {t: "text", text: "web-0", onClick: {t: "action", k: "a", id: "open", label: "Open", kind: "open", mutates: false}}},
  {id: "text-copy", value: {t: "text", text: "10.0.0.12", copy: "10.0.0.12"}},

  {id: "badge", value: {t: "badge", text: "Ready", tone: "ok"}},
  {id: "badge-none", value: {t: "badge", text: "Unknown"}},
  {id: "badge-neutral", value: {t: "badge", text: "Pending", tone: "neutral"}},
  {id: "badge-warn", value: {t: "badge", text: "Expiring", tone: "warn"}},
  {id: "badge-error", value: {t: "badge", text: "Failed", tone: "error", tooltip: "Back-off pulling image"}},
  {id: "badge-info", value: {t: "badge", text: "Issuing", tone: "info"}},
  {id: "badge-dot", value: {t: "badge", text: "Healthy", tone: "ok", variant: "dot"}},

  {id: "time", value: {t: "time", at: "2026-11-28T12:00:00Z"}},
  {id: "time-future", value: {t: "time", at: "2026-12-30T12:00:00Z", tone: "ok"}},
  {id: "time-absolute", value: {t: "time", at: "2026-11-28T12:00:00Z", format: "absolute"}},
  {id: "time-date", value: {t: "time", at: "2026-11-28T12:00:00Z", format: "date"}},
  {id: "time-both", value: {t: "time", at: "2026-11-28T12:00:00Z", format: "both"}},

  {id: "duration", value: {t: "duration", seconds: 600, text: "10m"}},
  {id: "duration-since", value: {t: "duration", since: "2026-12-01T11:55:48Z"}},
  {id: "duration-until", value: {t: "duration", until: "2026-12-01T14:30:00Z", precision: 1}},

  {id: "number", value: {t: "number", value: 1234, text: "1,234"}},
  {id: "number-unit", value: {t: "number", value: 0.42, text: "42 %", tone: "warn"}},

  {id: "quantity", value: {t: "quantity", value: 67_327_352_832, text: "62.7 GiB", raw: "65749368Ki"}},
  {id: "quantity-of", value: {t: "quantity", value: 1.5, text: "1.5 / 4 cores", raw: "1500m", of: "4"}},

  {id: "bool-true", value: {t: "bool", value: true, text: "Yes"}},
  {id: "bool-false", value: {t: "bool", value: false, text: "Disabled", tone: "neutral"}},

  {id: "progress", value: {t: "progress", fraction: 0.42}},
  {id: "progress-label", value: {t: "progress", fraction: 0.8, label: "4 of 5 replicas", tone: "ok"}},
  {id: "progress-range", value: {t: "progress", timeRange: {start: "2026-11-01T12:00:00Z", end: "2026-12-31T12:00:00Z"}, tone: "warn"}, name: "Lifetime used"},
  {id: "progress-indeterminate", value: {t: "progress", indeterminate: true, label: "Syncing"}},

  {id: "meter", value: {t: "meter", value: 3, min: 1, max: 10, label: "3 / 10"}, name: "Replicas"},
  {id: "meter-threshold", value: {t: "meter", value: 9.5, max: 10, fraction: 0.95, label: "9.5 / 10 GiB"}, name: "Memory quota"},
  {id: "meter-markers", value: {t: "meter", value: 4, min: 0, max: 10, fraction: 0.4, label: "4 / 10", markers: [{at: 0.6, label: "desired"}]}, name: "Replicas"},

  {id: "ref", value: {t: "ref", ref: {gvr: "apps.v1.deployments", kind: "Deployment", namespace: "prod", name: "web"}}},
  {id: "ref-kind", value: {t: "ref", ref: {gvr: "apps.v1.deployments", kind: "Deployment", namespace: "prod", name: "web"}, showKind: true}},
  {id: "ref-unserved", value: {t: "ref", ref: {group: "source.toolkit.fluxcd.io", kind: "GitRepository", name: "infra", served: false}}},

  {id: "link", value: {t: "link", url: "https://example.com/docs/runbook", safe: true}},
  {id: "link-text", value: {t: "link", url: "https://example.com/dashboards/42", text: "Dashboard", safe: true}},
  {id: "link-unsafe", value: {t: "link", url: "javascript:alert(1)", safe: false}},

  {
    id: "chips",
    value: {
      t: "chips",
      items: [
        {text: "node-role.kubernetes.io/control-plane:NoSchedule", tone: "warn"},
        {text: "dedicated=gpu:NoExecute", tone: "error"},
      ],
    },
  },
  {id: "chips-more", value: {t: "chips", items: [{text: "a"}, {text: "b"}], more: 3}},
  {id: "chips-ref", value: {t: "chips", items: [{text: "web-0", ref: {gvr: "core.v1.pods", kind: "Pod", namespace: "prod", name: "web-0"}}]}},
  {
    id: "chips-square",
    value: {
      t: "chips",
      variant: "square",
      items: [
        {text: "init", tone: "neutral", tooltip: "init: completed"},
        {text: "app", tone: "error", tooltip: "app: CrashLoopBackOff"},
      ],
    },
  },

  {id: "labels", value: {t: "labels", items: [{key: "app", value: "web"}, {key: "tier", value: "frontend"}], filterLink: true, gvr: "core.v1.pods"}},
  {id: "labels-more", value: {t: "labels", items: [{key: "app", value: "web"}], more: 4, filterLink: false}},

  {id: "icon", value: {t: "icon", icon: "lock", label: "Read-only"}},
  {id: "icon-tone", value: {t: "icon", icon: "triangle-alert", label: "Warning", tone: "warn"}},
  {id: "icon-unknown", value: {t: "icon", icon: "not-an-icon", label: "Mystery"}},

  {id: "image", value: {t: "image", src: "/plugins/cert-manager/assets/logo.svg", alt: "cert-manager", size: "s"}},
  {id: "image-remote", value: {t: "image", src: "https://tracker.example.com/pixel.png", alt: "Tracker"}},

  {id: "secret", value: {t: "secret", key: "tls.crt", name: "web-tls", namespace: "prod"}},

  {id: "sparkline", value: {t: "sparkline", points: [0.08, 0.12, 0.24, 0.1, 0.12], unit: "cpu"}, name: "CPU"},
  {id: "sparkline-usage", value: {t: "sparkline", usage: "memory", ref: {gvr: "core.v1.pods", namespace: "prod", name: "web-0"}}, points: [1_073_741_824, 1_610_612_736]},
  {id: "sparkline-pending", value: {t: "sparkline", usage: "cpu", ref: {gvr: "core.v1.pods", namespace: "prod", name: "web-0"}}},
];

const STATES: State[] = ["pending", "error", "unavailable", "empty", "stale"];
const ERRORS: Partial<Record<State, string>> = {
  error: "no such key: status.phase",
  unavailable: "Plugin cert-manager-ui is disabled",
};

/** The first fixture of each type, in each state. */
const IN_STATES: ValueFixture[] = NORMAL.filter((f, i) => NORMAL.findIndex((g) => g.value.t === f.value.t) === i).flatMap((f) =>
  STATES.map((state) => ({
    ...f,
    id: `${f.value.t}@${state}`,
    value: {...f.value, state, error: ERRORS[state], ...(state === "empty" && f.value.t === "text" ? {empty: "none"} : {})} as Value,
  })),
);

export const VALUE_FIXTURES: ValueFixture[] = [...NORMAL, ...IN_STATES];
