import {describe, it, expect} from "vitest";
import {
  groupContainers,
  containerStateInfo,
  lastExit,
  decodeExitCode,
  podDiagnosis,
  resolveLogContainer,
  probeSummaries,
  envSource,
  envFromSources,
  mountSource,
  resourceSummary,
  containerSquares,
  squareTooltip,
} from "$lib/kubernetes/containers";

describe("groupContainers", () => {
  it("splits native sidecars (init with restartPolicy Always) from init containers", () => {
    const spec = {
      containers: [{name: "app"}],
      initContainers: [
        {name: "migrate"},
        {name: "proxy", restartPolicy: "Always"},
      ],
      ephemeralContainers: [{name: "debugger"}],
    };
    const g = groupContainers(spec);
    expect(g.containers.map((c) => c.name)).toEqual(["app"]);
    expect(g.sidecars.map((c) => c.name)).toEqual(["proxy"]);
    expect(g.init.map((c) => c.name)).toEqual(["migrate"]);
    expect(g.ephemeral.map((c) => c.name)).toEqual(["debugger"]);
  });

  it("handles missing spec", () => {
    const g = groupContainers(undefined);
    expect(g.containers).toEqual([]);
    expect(g.sidecars).toEqual([]);
    expect(g.init).toEqual([]);
    expect(g.ephemeral).toEqual([]);
  });
});

describe("containerStateInfo", () => {
  it("reports running with startedAt", () => {
    const info = containerStateInfo({state: {running: {startedAt: "2026-07-14T00:00:00Z"}}});
    expect(info.kind).toBe("running");
    expect(info.label).toBe("Running");
    expect(info.since).toBe("2026-07-14T00:00:00Z");
  });

  it("reports waiting with reason and message", () => {
    const info = containerStateInfo({
      state: {waiting: {reason: "CrashLoopBackOff", message: "back-off 5m0s restarting failed container"}},
    });
    expect(info.kind).toBe("waiting");
    expect(info.label).toBe("CrashLoopBackOff");
    expect(info.message).toBe("back-off 5m0s restarting failed container");
  });

  it("reports terminated with reason and exit code", () => {
    const info = containerStateInfo({state: {terminated: {reason: "Completed", exitCode: 0}}});
    expect(info.kind).toBe("terminated");
    expect(info.label).toBe("Completed");
    expect(info.exitCode).toBe(0);
  });

  it("reports unknown without status", () => {
    expect(containerStateInfo(undefined).kind).toBe("unknown");
  });
});

describe("lastExit", () => {
  it("extracts lastState.terminated", () => {
    const lx = lastExit({
      lastState: {terminated: {reason: "OOMKilled", exitCode: 137, finishedAt: "2026-07-14T10:00:00Z"}},
    });
    expect(lx).toEqual({reason: "OOMKilled", exitCode: 137, finishedAt: "2026-07-14T10:00:00Z"});
  });

  it("returns null when there was no previous termination", () => {
    expect(lastExit({state: {running: {}}})).toBeNull();
    expect(lastExit(undefined)).toBeNull();
  });
});

describe("probeSummaries", () => {
  it("summarizes http, tcp, exec and grpc probes", () => {
    const c = {
      livenessProbe: {httpGet: {path: "/healthz", port: 8080}},
      readinessProbe: {tcpSocket: {port: 5432}},
      startupProbe: {exec: {command: ["cat", "/ready"]}},
    };
    const probes = probeSummaries(c);
    expect(probes).toEqual([
      {kind: "liveness", text: "HTTP :8080/healthz"},
      {kind: "readiness", text: "TCP :5432"},
      {kind: "startup", text: "exec"},
    ]);
    expect(probeSummaries({livenessProbe: {grpc: {port: 9090}}})).toEqual([{kind: "liveness", text: "gRPC :9090"}]);
  });

  it("returns empty array without probes", () => {
    expect(probeSummaries({})).toEqual([]);
  });
});

describe("envSource", () => {
  it("returns null for plain values", () => {
    expect(envSource({name: "MODE", value: "prod"})).toBeNull();
  });

  it("resolves secretKeyRef with link", () => {
    expect(envSource({name: "PASS", valueFrom: {secretKeyRef: {name: "db-creds", key: "password"}}})).toEqual({
      text: "secret/db-creds › password",
      gvr: "core.v1.secrets",
      name: "db-creds",
    });
  });

  it("resolves configMapKeyRef with link", () => {
    expect(envSource({name: "URL", valueFrom: {configMapKeyRef: {name: "app-config", key: "url"}}})).toEqual({
      text: "configmap/app-config › url",
      gvr: "core.v1.configmaps",
      name: "app-config",
    });
  });

  it("resolves fieldRef and resourceFieldRef as text only", () => {
    expect(envSource({name: "IP", valueFrom: {fieldRef: {fieldPath: "status.podIP"}}})).toEqual({text: "field status.podIP"});
    expect(envSource({name: "MEM", valueFrom: {resourceFieldRef: {resource: "limits.memory"}}})).toEqual({
      text: "resource limits.memory",
    });
  });
});

describe("envFromSources", () => {
  it("resolves configMapRef and secretRef", () => {
    const c = {envFrom: [{configMapRef: {name: "common"}}, {secretRef: {name: "creds"}, prefix: "DB_"}]};
    expect(envFromSources(c)).toEqual([
      {text: "configmap/common", gvr: "core.v1.configmaps", name: "common"},
      {text: "DB_* from secret/creds", gvr: "core.v1.secrets", name: "creds"},
    ]);
  });
});

describe("mountSource", () => {
  const volumes = [
    {name: "data", persistentVolumeClaim: {claimName: "pg-data"}},
    {name: "cfg", configMap: {name: "app-config"}},
    {name: "tls", secret: {secretName: "tls-cert"}},
    {name: "tmp", emptyDir: {}},
    {name: "host", hostPath: {path: "/var/log"}},
  ];

  it("resolves pvc, configmap and secret volumes with links", () => {
    expect(mountSource({name: "data", mountPath: "/var/lib/pg"}, volumes)).toEqual({
      text: "pvc/pg-data",
      gvr: "core.v1.persistentvolumeclaims",
      name: "pg-data",
    });
    expect(mountSource({name: "cfg", mountPath: "/etc/app"}, volumes)).toEqual({
      text: "configmap/app-config",
      gvr: "core.v1.configmaps",
      name: "app-config",
    });
    expect(mountSource({name: "tls", mountPath: "/etc/tls"}, volumes)).toEqual({
      text: "secret/tls-cert",
      gvr: "core.v1.secrets",
      name: "tls-cert",
    });
  });

  it("resolves non-linkable volumes as text", () => {
    expect(mountSource({name: "tmp", mountPath: "/tmp"}, volumes)).toEqual({text: "emptyDir"});
    expect(mountSource({name: "host", mountPath: "/logs"}, volumes)).toEqual({text: "hostPath /var/log"});
  });

  it("falls back to the mount name when the volume is unknown", () => {
    expect(mountSource({name: "ghost", mountPath: "/x"}, volumes)).toEqual({text: "ghost"});
  });
});

describe("resourceSummary", () => {
  it("formats req/limit pairs", () => {
    expect(
      resourceSummary({requests: {cpu: "100m", memory: "128Mi"}, limits: {cpu: "500m", memory: "512Mi"}}),
    ).toBe("CPU 100m / 500m · Mem 128Mi / 512Mi");
  });

  it("shows dashes for missing sides and includes ephemeral storage as Disk", () => {
    expect(resourceSummary({limits: {"ephemeral-storage": "1Gi"}})).toBe("Disk — / 1Gi");
  });

  it("returns empty string without resources", () => {
    expect(resourceSummary(undefined)).toBe("");
    expect(resourceSummary({})).toBe("");
  });
});

describe("decodeExitCode", () => {
  it("decodes 137 as OOM when reason says so", () => {
    expect(decodeExitCode(137, "OOMKilled")).toBe("SIGKILL (out of memory)");
  });
  it("decodes 137 generically without reason", () => {
    expect(decodeExitCode(137)).toBe("SIGKILL — OOM or forced kill");
  });
  it("decodes common codes", () => {
    expect(decodeExitCode(143)).toBe("SIGTERM — graceful shutdown");
    expect(decodeExitCode(139)).toBe("SIGSEGV — segmentation fault");
    expect(decodeExitCode(127)).toBe("command not found");
    expect(decodeExitCode(126)).toBe("command not executable");
    expect(decodeExitCode(1)).toBe("application error");
    expect(decodeExitCode(0)).toBe("success");
  });
  it("decodes other signals generically", () => {
    expect(decodeExitCode(130)).toBe("signal 2");
  });
  it("falls back to exit N", () => {
    expect(decodeExitCode(2)).toBe("exit 2");
  });
});

describe("podDiagnosis", () => {
  it("hides for a healthy running pod", () => {
    const obj = {status: {phase: "Running", containerStatuses: [
      {name: "app", ready: true, state: {running: {}}},
    ]}};
    expect(podDiagnosis(obj).show).toBe(false);
  });
  it("hides for a completed pod", () => {
    const obj = {status: {phase: "Succeeded", containerStatuses: [
      {name: "app", ready: false, state: {terminated: {reason: "Completed", exitCode: 0}}},
    ]}};
    expect(podDiagnosis(obj).show).toBe(false);
  });
  it("shows pod-level eviction reason and message", () => {
    const obj = {status: {phase: "Failed", reason: "Evicted", message: "low on memory"}};
    const d = podDiagnosis(obj);
    expect(d.show).toBe(true);
    expect(d.reason).toBe("Evicted");
    expect(d.message).toBe("low on memory");
  });
  it("counts unhealthy containers", () => {
    const obj = {status: {phase: "Running", containerStatuses: [
      {name: "app", ready: false, state: {waiting: {reason: "CrashLoopBackOff"}}},
      {name: "side", ready: true, state: {running: {}}},
    ]}};
    const d = podDiagnosis(obj);
    expect(d.show).toBe(true);
    expect(d.unhealthy).toBe(1);
    expect(d.total).toBe(2);
  });
  it("ignores ContainerCreating as unhealthy", () => {
    const obj = {status: {phase: "Pending", containerStatuses: [
      {name: "app", ready: false, state: {waiting: {reason: "ContainerCreating"}}},
    ]}};
    expect(podDiagnosis(obj).show).toBe(false);
  });
  it("skips native sidecars but flags failed init", () => {
    const obj = {status: {phase: "Pending", initContainerStatuses: [
      {name: "proxy", started: true, ready: true, state: {running: {}}},
      {name: "migrate", state: {terminated: {reason: "Error", exitCode: 1}}},
    ]}};
    expect(podDiagnosis(obj).show).toBe(true);
  });
});

describe("resolveLogContainer", () => {
  const names = [{name: "app"}, {name: "sidecar"}, {name: "init-setup"}];

  it("passes through a container that exists on the pod", () => {
    expect(resolveLogContainer("sidecar", names)).toBe("sidecar");
  });

  it("keeps the empty string — it means All, and the backend fans out over every container", () => {
    expect(resolveLogContainer("", names)).toBe("");
  });

  it("falls back to the first container when the selection is stale", () => {
    expect(resolveLogContainer("removed-container", names)).toBe("app");
  });

  it("returns empty for a pod with no containers", () => {
    expect(resolveLogContainer("app", [])).toBe("");
  });
});

const running = (name: string, ready = true, extra: Record<string, unknown> = {}) => ({
  name, ready, restartCount: 0, state: {running: {startedAt: "2026-07-28T14:03:11Z"}}, ...extra,
});
const waiting = (name: string, reason: string, extra: Record<string, unknown> = {}) => ({
  name, ready: false, restartCount: 0, state: {waiting: {reason}}, ...extra,
});
const terminated = (name: string, exitCode: number, extra: Record<string, unknown> = {}) => ({
  name, ready: false, restartCount: 0,
  state: {terminated: {exitCode, reason: exitCode === 0 ? "Completed" : "Error", finishedAt: "2026-07-28T14:02:58Z"}},
  ...extra,
});
const pod = (spec: Record<string, unknown>, status: Record<string, unknown> = {}, metadata: Record<string, unknown> = {}) => ({
  metadata, spec: {nodeName: "node-1", restartPolicy: "Always", ...spec}, status,
});

describe("containerSquares", () => {
  it("derives healthy, starting, crashloop, blocked and creating", () => {
    const obj = pod(
      {containers: [{name: "a"}, {name: "b"}, {name: "c"}, {name: "d"}, {name: "e"}]},
      {containerStatuses: [
        running("a"), running("b", false),
        waiting("c", "CrashLoopBackOff"), waiting("d", "ImagePullBackOff"), waiting("e", "ContainerCreating"),
      ]},
    );
    expect(containerSquares(obj).squares.map((s) => s.state))
      .toEqual(["healthy", "starting", "crashloop", "blocked", "creating"]);
  });

  it("derives completed and failed when settled", () => {
    const obj = pod(
      {containers: [{name: "ok"}, {name: "bad"}], restartPolicy: "Never"},
      {containerStatuses: [terminated("ok", 0), terminated("bad", 1)]},
    );
    expect(containerSquares(obj).squares.map((s) => s.state)).toEqual(["completed", "failed"]);
  });

  it("treats an empty nodeName as unscheduled for every container", () => {
    const obj = pod({nodeName: "", containers: [{name: "a"}, {name: "b"}]});
    expect(containerSquares(obj).squares.map((s) => s.state)).toEqual(["unscheduled", "unscheduled"]);
  });

  it("treats NodeLost as unscheduled despite running statuses", () => {
    const obj = pod({containers: [{name: "a"}]}, {reason: "NodeLost", containerStatuses: [running("a")]});
    const {squares} = containerSquares(obj);
    expect(squares[0].state).toBe("unscheduled");
    expect(squares[0].nodeLost).toBe(true);
  });

  it("flags terminating without changing states", () => {
    const obj = pod({containers: [{name: "a"}]}, {phase: "Running", containerStatuses: [running("a")]},
      {deletionTimestamp: "2026-07-28T14:05:00Z"});
    const result = containerSquares(obj);
    expect(result.terminating).toBe(true);
    expect(result.squares[0].state).toBe("healthy");
  });

  it("yields creating when scheduled but no status has been written", () => {
    const obj = pod({containers: [{name: "a"}]});
    expect(containerSquares(obj).squares[0].state).toBe("creating");
  });

  it("yields starting when ready is true but started is false", () => {
    const obj = pod({containers: [{name: "a"}]},
      {containerStatuses: [running("a", true, {started: false})]});
    expect(containerSquares(obj).squares[0].state).toBe("starting");
  });

  it("yields completed for a sidecar SIGTERMed during shutdown", () => {
    const obj = pod(
      {initContainers: [{name: "sidecar", restartPolicy: "Always"}], containers: [{name: "job"}]},
      {phase: "Succeeded",
       initContainerStatuses: [terminated("sidecar", 143)],
       containerStatuses: [terminated("job", 0)]},
    );
    expect(containerSquares(obj).squares.map((s) => s.state)).toEqual(["completed", "completed"]);
  });

  it("treats a successful init container as completed in a Running pod", () => {
    const obj = pod(
      {initContainers: [{name: "init-a"}], containers: [{name: "app"}]},
      {phase: "Running",
       initContainerStatuses: [terminated("init-a", 0)],
       containerStatuses: [running("app")]},
    );
    expect(containerSquares(obj).squares.map((s) => s.state)).toEqual(["completed", "healthy"]);
  });

  // The boundary of the test above: a plain init container is run once and is
  // done, but a native sidecar (restartPolicy Always) is restarted, so a clean
  // exit in a live pod is a gap before the restart -- not a completion. Widening
  // runOnce to cover all init containers would turn this green square amber.
  it("yields creating for a terminated native sidecar in a Running pod", () => {
    const obj = pod(
      {initContainers: [{name: "sidecar", restartPolicy: "Always"}], containers: [{name: "app"}]},
      {phase: "Running",
       initContainerStatuses: [terminated("sidecar", 0)],
       containerStatuses: [running("app")]},
    );
    expect(containerSquares(obj).squares.map((s) => s.state)).toEqual(["creating", "healthy"]);
  });

  it("treats a terminated ephemeral container as settled", () => {
    const obj = pod(
      {containers: [{name: "app"}], ephemeralContainers: [{name: "debug"}]},
      {phase: "Running",
       containerStatuses: [running("app")],
       ephemeralContainerStatuses: [terminated("debug", 0)]},
    );
    expect(containerSquares(obj).squares.map((s) => s.state)).toEqual(["healthy", "completed"]);
  });

  it("yields creating for a clean exit under restartPolicy Always", () => {
    const obj = pod({containers: [{name: "a"}]}, {phase: "Running", containerStatuses: [terminated("a", 0)]});
    expect(containerSquares(obj).squares[0].state).toBe("creating");
  });

  it("treats an unrecognised waiting reason as blocked", () => {
    const obj = pod({containers: [{name: "a"}]},
      {containerStatuses: [waiting("a", "SomeFutureKubeletReason")]});
    expect(containerSquares(obj).squares[0].state).toBe("blocked");
  });

  it("follows spec order when kubelet sorted statuses alphabetically", () => {
    const obj = pod(
      {containers: [{name: "zebra"}, {name: "alpha"}]},
      {containerStatuses: [running("alpha"), running("zebra", false)]},
    );
    const {squares} = containerSquares(obj);
    expect(squares.map((s) => s.name)).toEqual(["zebra", "alpha"]);
    expect(squares.map((s) => s.state)).toEqual(["starting", "healthy"]);
  });

  it("emits groups in init, main, ephemeral order", () => {
    const obj = pod({
      initContainers: [{name: "i"}], containers: [{name: "m"}], ephemeralContainers: [{name: "e"}],
    });
    expect(containerSquares(obj).squares.map((s) => s.group)).toEqual(["init", "main", "ephemeral"]);
  });

  it("marks restarted from restartCount", () => {
    const obj = pod({containers: [{name: "a"}, {name: "b"}]},
      {containerStatuses: [running("a", true, {restartCount: 3}), running("b")]});
    const {squares} = containerSquares(obj);
    expect(squares[0].restarted).toBe(true);
    expect(squares[0].restarts).toBe(3);
    expect(squares[1].restarted).toBe(false);
  });

  it("yields unscheduled for a status entry with no state field", () => {
    const obj = pod({containers: [{name: "a"}]},
      {containerStatuses: [{name: "a", ready: false, restartCount: 0}]});
    expect(containerSquares(obj).squares[0].state).toBe("unscheduled");
  });

  it("coerces a string restartCount", () => {
    const obj = pod({containers: [{name: "a"}]},
      {containerStatuses: [running("a", true, {restartCount: "3"})]});
    const [square] = containerSquares(obj).squares;
    expect(square.restarts).toBe(3);
    expect(square.restarted).toBe(true);
  });
});

describe("squareTooltip", () => {
  const squareFor = (obj: ReturnType<typeof pod>, i = 0) => containerSquares(obj).squares[i];

  it("names the container, state, readiness and start time", () => {
    const obj = pod({containers: [{name: "longhorn-manager"}]},
      {containerStatuses: [running("longhorn-manager", true, {restartCount: 3})]});
    const text = squareTooltip(squareFor(obj));
    expect(text.split("\n")[0]).toBe("longhorn-manager");
    expect(text).toContain("running · ready · restarted ×3");
    expect(text).toContain("Started at: 2026-07-28T14:03:11Z");
  });

  it("reports the waiting reason and decodes the last exit", () => {
    const obj = pod({containers: [{name: "csi-attacher"}]}, {containerStatuses: [
      waiting("csi-attacher", "CrashLoopBackOff", {
        restartCount: 7,
        lastState: {terminated: {exitCode: 137, reason: "OOMKilled"}},
      }),
    ]});
    const text = squareTooltip(squareFor(obj));
    expect(text).toContain("waiting · CrashLoopBackOff · restarted ×7");
    expect(text).toContain("Last exit:");
    expect(text).toContain("137");
  });

  it("reports terminated containers with their finish time", () => {
    const obj = pod({containers: [{name: "init-migrate"}], restartPolicy: "Never"},
      {containerStatuses: [terminated("init-migrate", 0)]});
    const text = squareTooltip(squareFor(obj));
    expect(text).toContain("terminated ·");
    expect(text).toContain("Finished at: 2026-07-28T14:02:58Z");
  });

  it("says node unreachable when the node is lost", () => {
    const obj = pod({containers: [{name: "a"}]}, {reason: "NodeLost", containerStatuses: [running("a")]});
    expect(squareTooltip(squareFor(obj))).toContain("node unreachable");
  });

  it("says no node assigned when unscheduled", () => {
    const obj = pod({nodeName: "", containers: [{name: "a"}]});
    expect(squareTooltip(squareFor(obj))).toContain("no node assigned");
  });

  it("does not stutter for an exit code it has no gloss for", () => {
    const obj = pod({containers: [{name: "a"}], restartPolicy: "Never"},
      {containerStatuses: [terminated("a", 5)]});
    expect(squareTooltip(containerSquares(obj).squares[0])).toContain("Error (5)");
  });

  it("pins the decodeExitCode fallback that exitSummary's stutter guard relies on", () => {
    // exitSummary suppresses the gloss when decodeExitCode has none, detected by
    // comparing against this exact fallback. If this assertion fails, update the
    // guard in exitSummary to match — do not just change the expectation.
    expect(decodeExitCode(5)).toBe("exit 5");
  });

  it("does not call a sidecar shutdown an error", () => {
    const obj = pod(
      {initContainers: [{name: "sidecar", restartPolicy: "Always"}], containers: [{name: "job"}]},
      {phase: "Succeeded",
       initContainerStatuses: [terminated("sidecar", 143)],
       containerStatuses: [terminated("job", 0)]},
    );
    const text = squareTooltip(containerSquares(obj).squares[0]);
    expect(text).toContain("stopped with the pod (143)");
    expect(text).not.toContain("Error");
  });

  it("says not ready for a running container failing readiness", () => {
    const obj = pod({containers: [{name: "a"}]}, {containerStatuses: [running("a", false)]});
    expect(squareTooltip(containerSquares(obj).squares[0])).toContain("running · not ready");
  });

  it("reports a blocked waiting reason without a last-exit line", () => {
    const obj = pod({containers: [{name: "a"}]}, {containerStatuses: [
      waiting("a", "ImagePullBackOff", {lastState: {terminated: {exitCode: 1, reason: "Error"}}}),
    ]});
    const text = squareTooltip(containerSquares(obj).squares[0]);
    expect(text).toContain("waiting · ImagePullBackOff");
    expect(text).not.toContain("Last exit:");
  });

  it("omits the last-exit line for a healthy container that restarted", () => {
    const obj = pod({containers: [{name: "a"}]}, {containerStatuses: [
      running("a", true, {restartCount: 3, lastState: {terminated: {exitCode: 1, reason: "Error"}}}),
    ]});
    const text = squareTooltip(containerSquares(obj).squares[0]);
    expect(text).toContain("restarted ×3");
    expect(text).not.toContain("Last exit:");
  });

  it("omits the timestamp line when there is none", () => {
    const obj = pod({containers: [{name: "a"}]},
      {containerStatuses: [{name: "a", ready: true, restartCount: 0, state: {running: {}}}]});
    const text = squareTooltip(containerSquares(obj).squares[0]);
    expect(text.split("\n")).toHaveLength(2);
    expect(text).not.toContain("Started at:");
  });
});
