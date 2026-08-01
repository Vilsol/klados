import type {KubernetesResource} from "$lib/types";

export interface ContainerGroups {
  containers: KubernetesResource[];
  sidecars: KubernetesResource[];
  init: KubernetesResource[];
  ephemeral: KubernetesResource[];
}

export function groupContainers(spec: KubernetesResource | undefined): ContainerGroups {
  const initAll: KubernetesResource[] = spec?.initContainers ?? [];
  return {
    containers: spec?.containers ?? [],
    sidecars: initAll.filter((c) => c.restartPolicy === "Always"),
    init: initAll.filter((c) => c.restartPolicy !== "Always"),
    ephemeral: spec?.ephemeralContainers ?? [],
  };
}

export interface StateInfo {
  kind: "running" | "waiting" | "terminated" | "unknown";
  label: string;
  message?: string;
  since?: string;
  exitCode?: number;
}

export function containerStateInfo(status: KubernetesResource | undefined): StateInfo {
  const state = status?.state;
  if (state?.running) {
    return {kind: "running", label: "Running", since: state.running.startedAt};
  }
  if (state?.waiting) {
    return {kind: "waiting", label: state.waiting.reason || "Waiting", message: state.waiting.message};
  }
  if (state?.terminated) {
    return {
      kind: "terminated",
      label: state.terminated.reason || "Terminated",
      message: state.terminated.message,
      exitCode: state.terminated.exitCode,
    };
  }
  return {kind: "unknown", label: "Unknown"};
}

export interface LastExit {
  reason: string;
  exitCode: number;
  finishedAt?: string;
}

export function lastExit(status: KubernetesResource | undefined): LastExit | null {
  const t = status?.lastState?.terminated;
  if (!t) return null;
  return {reason: t.reason || "Terminated", exitCode: t.exitCode ?? 0, finishedAt: t.finishedAt};
}

export interface ProbeInfo {
  kind: "liveness" | "readiness" | "startup";
  text: string;
}

function probeText(probe: KubernetesResource): string {
  if (probe.httpGet) {
    const scheme = probe.httpGet.scheme === "HTTPS" ? "HTTPS" : "HTTP";
    return `${scheme} :${probe.httpGet.port}${probe.httpGet.path ?? ""}`;
  }
  if (probe.tcpSocket) return `TCP :${probe.tcpSocket.port}`;
  if (probe.grpc) return `gRPC :${probe.grpc.port}`;
  if (probe.exec) return "exec";
  return "probe";
}

export function probeSummaries(c: KubernetesResource): ProbeInfo[] {
  const out: ProbeInfo[] = [];
  if (c.livenessProbe) out.push({kind: "liveness", text: probeText(c.livenessProbe)});
  if (c.readinessProbe) out.push({kind: "readiness", text: probeText(c.readinessProbe)});
  if (c.startupProbe) out.push({kind: "startup", text: probeText(c.startupProbe)});
  return out;
}

export interface RefLink {
  text: string;
  gvr?: string;
  name?: string;
}

export function envSource(e: KubernetesResource): RefLink | null {
  const vf = e.valueFrom;
  if (!vf) return null;
  if (vf.secretKeyRef) {
    return {text: `secret/${vf.secretKeyRef.name} › ${vf.secretKeyRef.key}`, gvr: "core.v1.secrets", name: vf.secretKeyRef.name};
  }
  if (vf.configMapKeyRef) {
    return {
      text: `configmap/${vf.configMapKeyRef.name} › ${vf.configMapKeyRef.key}`,
      gvr: "core.v1.configmaps",
      name: vf.configMapKeyRef.name,
    };
  }
  if (vf.fieldRef) return {text: `field ${vf.fieldRef.fieldPath}`};
  if (vf.resourceFieldRef) return {text: `resource ${vf.resourceFieldRef.resource}`};
  return {text: "(computed)"};
}

export function envFromSources(c: KubernetesResource): RefLink[] {
  return (c.envFrom ?? []).map((src: KubernetesResource): RefLink => {
    const prefix = src.prefix ? `${src.prefix}* from ` : "";
    if (src.configMapRef) {
      return {text: `${prefix}configmap/${src.configMapRef.name}`, gvr: "core.v1.configmaps", name: src.configMapRef.name};
    }
    if (src.secretRef) {
      return {text: `${prefix}secret/${src.secretRef.name}`, gvr: "core.v1.secrets", name: src.secretRef.name};
    }
    return {text: `${prefix}envFrom`};
  });
}

export function mountSource(mount: KubernetesResource, volumes: KubernetesResource[]): RefLink {
  const vol = volumes.find((v) => v.name === mount.name);
  if (!vol) return {text: mount.name ?? "volume"};
  if (vol.persistentVolumeClaim) {
    return {
      text: `pvc/${vol.persistentVolumeClaim.claimName}`,
      gvr: "core.v1.persistentvolumeclaims",
      name: vol.persistentVolumeClaim.claimName,
    };
  }
  if (vol.configMap) return {text: `configmap/${vol.configMap.name}`, gvr: "core.v1.configmaps", name: vol.configMap.name};
  if (vol.secret) return {text: `secret/${vol.secret.secretName}`, gvr: "core.v1.secrets", name: vol.secret.secretName};
  if (vol.emptyDir) return {text: "emptyDir"};
  if (vol.hostPath) return {text: `hostPath ${vol.hostPath.path}`};
  if (vol.projected) return {text: "projected"};
  if (vol.downwardAPI) return {text: "downwardAPI"};
  const kind = Object.keys(vol).find((k) => k !== "name");
  return {text: kind ?? "volume"};
}

export function resourceSummary(resources: KubernetesResource | undefined): string {
  if (!resources) return "";
  const req = resources.requests ?? {};
  const lim = resources.limits ?? {};
  const parts: string[] = [];
  const pair = (label: string, key: string) => {
    if (req[key] || lim[key]) parts.push(`${label} ${req[key] ?? "—"} / ${lim[key] ?? "—"}`);
  };
  pair("CPU", "cpu");
  pair("Mem", "memory");
  pair("Disk", "ephemeral-storage");
  return parts.join(" · ");
}

export function decodeExitCode(code: number, reason?: string): string {
  switch (code) {
    case 0:
      return "success";
    case 1:
      return "application error";
    case 126:
      return "command not executable";
    case 127:
      return "command not found";
    case 137:
      return reason === "OOMKilled" ? "SIGKILL (out of memory)" : "SIGKILL — OOM or forced kill";
    case 139:
      return "SIGSEGV — segmentation fault";
    case 143:
      return "SIGTERM — graceful shutdown";
  }
  if (code > 128 && code < 165) return `signal ${code - 128}`;
  return `exit ${code}`;
}

/**
 * Resolve the container to stream logs for. `selected` is "" when the user
 * picked "All" — the backend fans out over every container in that case, so
 * it must survive; only a selection that no longer exists on the pod gets
 * snapped back to the first container.
 */
export function resolveLogContainer(selected: string, containers: KubernetesResource[]): string {
  if (selected === "" || containers.some((c) => c.name === selected)) {
    return selected;
  }
  return containers[0]?.name ?? "";
}

export interface PodDiagnosis {
  show: boolean;
  reason?: string;
  message?: string;
  unhealthy: number;
  total: number;
}

function isContainerUnhealthy(cs: KubernetesResource): boolean {
  const w = cs.state?.waiting;
  if (w?.reason && w.reason !== "ContainerCreating" && w.reason !== "PodInitializing") return true;
  const t = cs.state?.terminated;
  if (t && (t.exitCode ?? 0) !== 0) return true;
  return false;
}

export function podDiagnosis(obj: KubernetesResource | undefined): PodDiagnosis {
  const status = obj?.status ?? {};
  const statuses: KubernetesResource[] = status.containerStatuses ?? [];
  const initStatuses: KubernetesResource[] = status.initContainerStatuses ?? [];
  let unhealthy = 0;
  for (const cs of statuses) if (isContainerUnhealthy(cs)) unhealthy++;
  let initFailed = false;
  for (const cs of initStatuses) {
    if (cs.started && cs.ready) continue; // native sidecar
    if (isContainerUnhealthy(cs)) initFailed = true;
  }
  const reason: string | undefined = status.reason;
  const show = Boolean(reason) || unhealthy > 0 || initFailed;
  return {show, reason, message: status.message, unhealthy, total: statuses.length};
}

export type SquareState =
  | "unscheduled" | "creating" | "starting" | "healthy"
  | "crashloop" | "failed" | "completed" | "blocked";

export type SquareGroup = "init" | "main" | "ephemeral";

export interface ContainerSquare {
  name: string;
  group: SquareGroup;
  state: SquareState;
  restarts: number;
  restarted: boolean;
  nodeLost: boolean;
  status?: KubernetesResource;
}

export interface ContainerSquaresResult {
  squares: ContainerSquare[];
  terminating: boolean;
}

// Only these waiting reasons are benign. Everything else — including reasons
// added by future kubelet releases — renders as a problem, deliberately.
const BENIGN_WAITING = new Set(["ContainerCreating", "PodInitializing", ""]);

function asArray(value: unknown): KubernetesResource[] {
  return Array.isArray(value) ? (value as KubernetesResource[]) : [];
}

function statusesByName(list: KubernetesResource[] | undefined): Map<string, KubernetesResource> {
  const map = new Map<string, KubernetesResource>();
  for (const s of asArray(list)) {
    if (typeof s?.name === "string") map.set(s.name, s);
  }
  return map;
}

interface StateCtx {
  restartPolicy: string;
  terminal: boolean;
  shuttingDown: boolean;
  restartableInit: boolean;
  runOnce: boolean;
}

function squareState(cs: KubernetesResource | undefined, ctx: StateCtx): SquareState {
  if (!cs) return "creating";

  const term = cs.state?.terminated;
  if (term) {
    // Restartable init containers are SIGTERMed last, so a non-zero exit during
    // shutdown is normal, not a failure.
    if (ctx.restartableInit && ctx.shuttingDown) return "completed";
    const exit = Number(term.exitCode ?? 0);
    const settled =
      ctx.terminal ||
      ctx.runOnce ||
      ctx.restartPolicy === "Never" ||
      (ctx.restartPolicy === "OnFailure" && exit === 0);
    if (!settled) return "creating";
    return exit === 0 ? "completed" : "failed";
  }

  if (cs.state?.running) {
    // `started` is false while a startupProbe is still failing, even though
    // kubelet sets ready=true when no readinessProbe is defined.
    return cs.ready === true && cs.started !== false ? "healthy" : "starting";
  }

  const wait = cs.state?.waiting;
  if (wait) {
    const reason = String(wait.reason ?? "");
    if (reason === "CrashLoopBackOff") return "crashloop";
    return BENIGN_WAITING.has(reason) ? "creating" : "blocked";
  }

  return "unscheduled";
}

export function containerSquares(obj: KubernetesResource | undefined): ContainerSquaresResult {
  const spec = obj?.spec ?? {};
  const status = obj?.status ?? {};
  const phase = String(status.phase ?? "");
  const terminal = phase === "Succeeded" || phase === "Failed";
  const deleting = Boolean(obj?.metadata?.deletionTimestamp);
  const nodeLost = String(status.reason ?? "") === "NodeLost";
  const unscheduled = !spec.nodeName || nodeLost;

  const ctxBase = {
    restartPolicy: String(spec.restartPolicy ?? "Always"),
    terminal,
    shuttingDown: terminal || deleting,
  };

  const groups: {group: SquareGroup; specs: KubernetesResource[]; statuses: Map<string, KubernetesResource>}[] = [
    {group: "init", specs: asArray(spec.initContainers), statuses: statusesByName(status.initContainerStatuses)},
    {group: "main", specs: asArray(spec.containers), statuses: statusesByName(status.containerStatuses)},
    {group: "ephemeral", specs: asArray(spec.ephemeralContainers), statuses: statusesByName(status.ephemeralContainerStatuses)},
  ];

  const squares: ContainerSquare[] = [];
  for (const {group, specs, statuses} of groups) {
    // Iterate spec, not status: kubelet sorts main container statuses
    // alphabetically, so status order is guaranteed to differ from the manifest.
    for (const c of specs) {
      const name = String(c?.name ?? "");
      const cs = statuses.get(name);
      const restarts = Number(cs?.restartCount ?? 0);
      squares.push({
        name,
        group,
        restarts,
        restarted: restarts > 0,
        nodeLost,
        status: cs,
        state: unscheduled
          ? "unscheduled"
          : squareState(cs, {
              ...ctxBase,
              restartableInit: group === "init" && c?.restartPolicy === "Always",
              // Successful init containers are never re-run, and ephemeral
              // containers are never restarted at all — the pod's restartPolicy
              // governs app containers only.
              runOnce: group === "ephemeral" || (group === "init" && c?.restartPolicy !== "Always"),
            }),
      });
    }
  }

  return {squares, terminating: deleting && !terminal};
}

function exitSummary(code: number, reason?: string): string {
  const decoded = decodeExitCode(code, reason);
  const head = reason ? `${reason} (${code})` : `exit ${code}`;
  // decodeExitCode falls back to `exit N` for codes it has no gloss for;
  // appending that to `exit N` would just stutter.
  return decoded === `exit ${code}` ? head : `${head} — ${decoded}`;
}

export function squareTooltip(sq: ContainerSquare): string {
  const suffix = sq.restarted ? ` · restarted ×${sq.restarts}` : "";
  const lines = [sq.name];

  if (sq.nodeLost) {
    lines.push(`node unreachable${suffix}`);
    return lines.join("\n");
  }
  if (!sq.status) {
    lines.push(sq.state === "unscheduled" ? `no node assigned${suffix}` : `waiting · ContainerCreating${suffix}`);
    return lines.join("\n");
  }

  const info = containerStateInfo(sq.status);
  const exit = lastExit(sq.status);

  if (info.kind === "running") {
    const ready = sq.status.ready === true && sq.status.started !== false ? "ready" : "not ready";
    lines.push(`running · ${ready}${suffix}`);
    if (info.since) lines.push(`Started at: ${info.since}`);
  } else if (info.kind === "terminated") {
    // A restartable init container SIGTERMed during pod shutdown is classified
    // `completed`; reporting its non-zero exit as an error here would
    // contradict the square it belongs to.
    const stoppedWithPod = sq.state === "completed" && (info.exitCode ?? 0) !== 0;
    lines.push(stoppedWithPod
      ? `terminated · stopped with the pod (${info.exitCode})${suffix}`
      : `terminated · ${exitSummary(info.exitCode ?? 0, info.label)}${suffix}`);
    const finishedAt = sq.status.state?.terminated?.finishedAt;
    if (finishedAt) lines.push(`Finished at: ${finishedAt}`);
  } else if (info.kind === "waiting") {
    lines.push(`waiting · ${info.label}${suffix}`);
  } else {
    lines.push(`unknown${suffix}`);
  }

  if (sq.state === "crashloop" && exit) {
    lines.push(`Last exit: ${exitSummary(exit.exitCode, exit.reason)}`);
  }
  return lines.join("\n");
}
