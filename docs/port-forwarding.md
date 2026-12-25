# Kubernetes Port Forwarding in Go — How It Actually Works

A practical guide to implementing programmatic Kubernetes port forwarding in Go
using `client-go`. Covers the protocol, the libraries, pod resolution strategies,
reconnection logic, and the gotchas you'll hit along the way.

## The Protocol: SPDY, Sometimes Inside a WebSocket

`kubectl port-forward` isn't doing anything magical. Under the hood, Kubernetes
port forwarding uses SPDY (an HTTP/2 predecessor) to multiplex data streams over
a single connection to the API server. The flow is:

1. Your client asks for the pod's `portforward` subresource, with a `POST` for SPDY
   alone, or over a WebSocket where a proxy does not pass that:
   ```
   POST /api/v1/namespaces/{ns}/pods/{pod}/portforward   Upgrade: SPDY/3.1
   GET  /api/v1/namespaces/{ns}/pods/{pod}/portforward   Upgrade: websocket
   ```
2. The API server upgrades the HTTP connection. Through a WebSocket goes the same
   SPDY, as its binary messages (subprotocol `SPDY/3.1+portforward.k8s.io`).
3. Two SPDY streams are opened per forwarded port — one for data, one for errors.
4. The kubelet on the node proxies traffic between your SPDY streams and the
   target container port.

This is important to understand because it means: your traffic always routes
through the API server and kubelet. It is not a direct TCP connection to the pod.
Latency and throughput reflect that extra hop.

## Libraries You Need

All of these come from `k8s.io/client-go`:

| Package | Role |
|---|---|
| `k8s.io/client-go/tools/portforward` | The `PortForwarder` — manages the SPDY streams and local listener |
| `k8s.io/client-go/transport/spdy` | `RoundTripperFor()` creates the SPDY transport; `NewDialer()` creates the upgrade dialer |
| `k8s.io/client-go/transport/websocket` | The same for a WebSocket; `portforward.NewTunnelingConnection` puts SPDY into it |
| `k8s.io/client-go/rest` | The `*rest.Config` that carries cluster auth, TLS certs, etc. |

You'll also need `k8s.io/client-go/kubernetes` (or the dynamic client) to build
the portforward URL and to resolve pods.

## Minimal Working Example

Over SPDY alone; for the WebSocket see "SPDY and WebSockets" below.

```go
import (
    "fmt"
    "io"
    "net/http"

    "k8s.io/client-go/kubernetes"
    "k8s.io/client-go/rest"
    "k8s.io/client-go/tools/portforward"
    "k8s.io/client-go/transport/spdy"
)

func forward(config *rest.Config, clientset *kubernetes.Clientset,
    namespace, podName string, localPort, remotePort int,
    stopCh, readyCh chan struct{},
) error {
    // 1. Build the URL to the pod's portforward subresource
    url := clientset.CoreV1().RESTClient().Post().
        Resource("pods").
        Namespace(namespace).
        Name(podName).
        SubResource("portforward").
        URL()

    // 2. Create the SPDY transport + dialer
    transport, upgrader, err := spdy.RoundTripperFor(config)
    if err != nil {
        return fmt.Errorf("creating SPDY transport: %w", err)
    }
    dialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, "POST", url)

    // 3. Create the port forwarder
    ports := []string{fmt.Sprintf("%d:%d", localPort, remotePort)}
    fw, err := portforward.New(dialer, ports, stopCh, readyCh, io.Discard, io.Discard)
    if err != nil {
        return fmt.Errorf("creating forwarder: %w", err)
    }

    // 4. Blocks until stopCh is closed or the tunnel drops
    return fw.ForwardPorts()
}
```

Key points:
- `stopCh` — close this channel to tear down the tunnel.
- `readyCh` — the forwarder closes this once the local listener is bound and
  ready to accept connections. Don't send traffic before this fires.
- The last two args to `portforward.New()` are `io.Writer` for stdout/stderr from
  the tunnel. In production, pipe these to your logger or discard them.

## Auto-Assigning a Local Port

Pass `0` as the local port and the OS picks a free one. After `readyCh` fires,
call `fw.GetPorts()` to find out what was assigned:

```go
go func() {
    <-readyCh
    ports, _ := fw.GetPorts()
    if len(ports) > 0 {
        fmt.Printf("listening on 127.0.0.1:%d\n", ports[0].Local)
    }
}()
```

**Gotcha:** `GetPorts()` returns empty until the tunnel is actually established.
Only call it after `readyCh` is closed.

## Bridging `context.Context` and `stopCh`

`client-go`'s portforwarder predates Go contexts — it uses raw channels.
You'll almost certainly want to bridge the two:

```go
stopCh := make(chan struct{})
go func() {
    <-ctx.Done()
    close(stopCh)
}()
```

Don't close `stopCh` from multiple goroutines — closing an already-closed channel
panics. The context bridge pattern above is safe because `ctx.Done()` only fires
once.

## Resolving What to Forward To

Users think in terms of Services and Deployments. Kubernetes port forwarding only
works against **pods**. You need a resolution layer.

### Direct Pod Target

Trivial — use the pod name as-is. But consider: when a pod with a generated
name (a Deployment's `api-7f9c-x2`) dies, no pod of that name ever comes back.
A StatefulSet pod (`db-0`) is the exception: it is recreated under the same
name. Follow the pod's controller owner reference to tell the two apart.

### Selector-Based Resolution (Services, Deployments, StatefulSets)

The more robust approach:

1. Fetch the parent resource (Service, Deployment, etc.).
2. Extract its label selector:
   - **Services** use `spec.selector` (a flat `map[string]string`).
   - **Deployments/StatefulSets** use `spec.selector.matchLabels`.
3. List pods matching those labels.
4. Pick the best candidate.

**Pod ranking heuristic:** When multiple pods match, prefer:
1. Pods in `Running` phase over non-running.
2. Pods with the `Ready` condition over not-ready.
3. Newest creation timestamp as a tiebreaker (most likely to be up-to-date
   during a rolling update).

**Why not just pick a random running pod?** During rolling updates, you have both
old and new pods running simultaneously. Preferring the newest ready pod means
your forward follows the rollout naturally.

### Using the Dynamic Client

If you want to support arbitrary resource types without hardcoding each one, use
the dynamic client (`k8s.io/client-go/dynamic`) to fetch resources by GVR
(GroupVersionResource). This lets you handle Services, Deployments, StatefulSets,
and custom resources with the same code path — just parse `spec.selector` or
`spec.selector.matchLabels` from the unstructured object.

## Reconnection

SPDY tunnels drop. Pods get evicted. Nodes go away. If you're building anything
beyond a one-shot debug tool, you need reconnection logic.

### When to Reconnect

Separate a *tunnel drop* (the connection broke, the target still exists) from
the *target going away*:

- **Tunnel drops**: always retry with backoff, for every kind of target.
  client-go tears down the whole SPDY tunnel when any single forwarded
  connection errors (an app resetting one connection is enough), so drops are
  routine, not exceptional.
- **Selector-based targets** (Services, Deployments): re-resolve on every
  reconnect; the selector can resolve to a new pod. The user's intent is
  "forward to this service," not "forward to this specific pod."
- **StatefulSet pods**: wait for the pod to be recreated under the same name.
- **Generated-name pods**: once the pod is gone (404, terminating, or
  terminated), stop retrying. Keep the forward visible in a "target gone"
  state and notify the user; do not delete it while they look at it. klados
  removes it when it quits (see below).

### Exponential Backoff

A tight retry loop hammering the API server during an outage is a bad neighbor.
Use exponential backoff with a cap:

```go
backoff := time.Second
maxBackoff := 30 * time.Second

for {
    err := runTunnel(ctx, ...)
    if ctx.Err() != nil {
        return // stopped intentionally
    }

    select {
    case <-ctx.Done():
        return
    case <-time.After(backoff):
        backoff = min(backoff*2, maxBackoff)
    }
}
```

**Reset backoff on success.** When a tunnel connects and runs for a while before
dropping, reset to the initial backoff. Otherwise a forward that's been stable
for hours will wait 30 seconds after a brief blip.

### Re-Resolving the Pod

On each reconnect iteration, re-resolve the pod from the selector. Don't cache
the pod name — it may have been replaced. The sequence is:

1. Resolve pod from selector.
2. Open tunnel.
3. Tunnel drops.
4. Go to 1 (not 2 — the old pod may be gone).

### Services: forward to the `targetPort`

A Service's `port` is not what listens in the pod. Like
`kubectl port-forward svc/x 8080:80`, look up the ServicePort whose `port`
matches, take its `targetPort`, and if that is a name, resolve it against the
chosen pod's container ports. Do this on every reconnect: the replacement pod
may use a different number for the same named port.

## Gotchas and Hard-Won Lessons

### `ForwardPorts()` Blocks — Plan Your Goroutine Model

`ForwardPorts()` doesn't return until the tunnel dies. Each active forward needs
its own goroutine. If you're managing multiple forwards, you need a registry
(map of ID to cancel function) and a mutex.

### Port Conflicts

If you specify a local port that's already in use, `ForwardPorts()` will fail
immediately. Either use `0` for auto-assign, or be prepared to handle
`bind: address already in use` errors gracefully.

### The Tunnel Can Die Silently

`ForwardPorts()` sometimes returns `nil` error even when the tunnel is gone (e.g.,
the pod was deleted). Don't assume a nil error means "stopped cleanly by the user."
Check your context to distinguish intentional stops from unexpected drops.

### SPDY and WebSockets

SPDY has been deprecated since 2015, and some proxies in front of an API server do not
pass it. API servers take a WebSocket as well (KEP-4006): for a shell since Kubernetes
1.30, for a port-forward since 1.31. klados tries SPDY first and a WebSocket if that is
refused, for both (`internal/podstream`).

- **Why not the other way round, as `kubectl` does.** For whom SPDY works, nothing is
  gained by a WebSocket, and three things are lost. A role with only `create` gets a 403
  for each WebSocket, which costs a request and is in the cluster's audit log. A long
  transfer is slower (by a fifth, on loopback). And an API server from 1.30 to 1.35 ends
  the WebSocket of a shell itself and speaks SPDY to the kubelet: if the kubelet goes
  away under a running shell, it says that the program ended well, where SPDY has klados
  say "the connection was lost". That gap is left for those behind a proxy without SPDY,
  until the API server and the kubelet are 1.36. An API server that has no SPDY any more
  will refuse it, and the WebSocket follows by itself.
- **What is followed by a WebSocket.** An answer that refuses SPDY, after which nothing
  has begun: a 403 of a proxy (Envoy), the API server's "Upgrade request required" (nginx
  takes that header away by default), a 405, 426 or 501, and most other answers below 500
  that are not the API server's. Not what else the API server says, as a 403 for the
  user's rights or that a pod runs nowhere yet, nor what credentials or a kubelet are the
  reason of (401, 404, 429, 500), nor a cluster that is down or read-only.
- **What turns the order round**, for as long as klados is connected
  (`cluster.Connection.WebSocketFirst`): the second protocol opened where the first was
  refused, or the first one failed in a way after which a shell may be running: a bare
  502, 503 or 504, as a proxy makes one up when it fails at the API server's answer, or
  a connection that ended without an answer. A second shell is not klados' to start
  then. The user reads the error, and the next try goes the other way; a port-forward
  makes that try by itself after its backoff. With `client-go`'s own fallback
  (`NewFallbackDialer`, `NewFallbackExecutor`) the other protocol follows a bare 502
  at once, and never a connection that ends.
- **What turns it back.** The last way to fail may have been an accident, as the network
  that went away. So 5 minutes later the next shell or forward tries SPDY first once more
  (`Connection.SPDYBroke`). Behind a proxy that fails at SPDY each time this is one more
  error for the user, or one more wait, and no other for that connection. Where SPDY is
  refused, nothing is tried again: a WebSocket stays first.
- **Rights.** SPDY's `POST` needs `create` on `pods/portforward` or `pods/exec`, which is
  what klados' buttons go by. A WebSocket is a `GET` and needs `get`; since Kubernetes
  1.35 it needs `create` besides. So behind a proxy without SPDY the user needs both, and
  the refusal that klados shows names `get`.
- **The gate.** Each of the two requests passes the gate of the connection
  (`cluster/link.go`) by itself, with the kubeconfig's proxy, the context's TLS
  settings and its credentials: a tunnel is a write there, whatever its method.

### Auth and TLS

Both transports inherit auth from `*rest.Config`. If you're using token-based
auth (e.g., exec-based credential plugins like `aws-iam-authenticator`), be aware
that token refresh can race with long-lived tunnels. The tunnel itself doesn't
re-authenticate — if the API server drops the connection due to an expired token,
you'll see an opaque error from the SPDY layer. Your reconnect loop handles this
naturally, but it's worth knowing why a tunnel that ran for exactly 1 hour
suddenly died.

### Testing Without a Cluster

The tunnel setup is tightly coupled to real HTTP connections. To unit test
reconnection and lifecycle logic, inject the tunnel as a function:

```go
type tunnelFunc func(ctx context.Context, ..., onReady func(uint16)) error
```

Tests can provide a fake that simulates success, failure, or delayed readiness
without any network I/O. Test the SPDY layer separately with integration tests
against a real cluster (or `envtest`).

## How Klados Does It (`internal/portforward`)

Saved forwards in `config.json` are the desired state: `enabled` means "keep
this running whenever klados runs". The manager reconciles toward it:

- **At the start** klados connects every cluster with an enabled forward, not
  only the one it opens (`AppService.connectAtStart`). Such a cluster is
  connected and not activated: beyond the probe of its monitor it is asked for
  what its forwards need (the pod, or the Service or workload and its pods) and
  for nothing else, and no view opens on it by itself. Its context has
  `forForwards` until the user opens it; only then follows what a connect by hand
  brings (the scan for leftover volume browser pods, the plugins' event).
  - *The setting "Startup Behavior" says what is on the screen.* With "Show
    cluster chooser" that is the list of clusters, none is opened, and the
    forwards run all the same: they were left running, and the settings page says
    so. Whoever wants no connection at the start stops the forwards. That holds
    for a cluster that was disconnected by hand too: Disconnect lasts until
    klados quits. A klados that takes over from another one while it runs leaves
    alone what its user disconnected.
  - *No cluster waits for another.* `Connect` does not wait for the cluster, a
    kubeconfig entry that cannot be used is tried again a few times on its own,
    and none of it is on the way of the window.
  - *A login.* The credential plugins of all these clusters run at the start. If
    one takes longer than five seconds, or fails, a notice says which cluster it
    is, that klados connects to it for its port-forwards, and what is wrong, for as
    long as it is so.
  - Forwards that are parked under a context name, or whose kubeconfig is not
    listed when klados starts, connect nothing. On a read-only cluster forwards run
    as on any other.
- **At the end** klados removes the forwards of single pods that are gone
  (`Manager.DropGone`): those with the status `target-gone`, for which the
  cluster says once more, within two seconds, that it has no such pod, or that it
  ended. All of them go in one write of `config.json`, which replaces the file as
  a whole, so that a crash or a kill leaves the old file or the new one; what was
  not removed then is at the next quit. A signal (SIGTERM at a logout, SIGINT) is a
  quit like any other. What stays: a forward of a Service, a workload or a StatefulSet's pod; one whose pod
  was replaced by one of the same name, or is just being deleted; one whose cluster
  does not answer, or for which something else than the API server answers 404; and
  one that the user stopped.
- **One supervisor per forward ID**, created by an idempotent `ensure`. Starting
  a forward that is already running is a no-op, so a repeated Connect can never
  orphan a live tunnel. Operations on one ID (start, stop, edit, remove) apply
  their config change and the matching stop or start as one step, and `ensure`
  checks the saved entry and the connection atomically with creating the
  supervisor, so a Stop, Remove or disconnect racing a start never leaves a
  tunnel that nothing lists or can stop.
- **Lifecycle follows the cluster**, not RPCs: `cluster.Manager` hooks start
  supervisors on connect (`OnConnect`, which fires only for a new connection),
  stop them on disconnect (keeping `enabled`), and on recovery (`OnRecovery`)
  cut a pending backoff short and redial every tunnel in flight. A tunnel that
  looks up after an outage (laptop sleep, VPN switch) may be half-open:
  client-go sends SPDY pings but ignores their failures, so it only notices a
  dead socket when the kernel gives up on it, many minutes later. The health
  monitor's probe has a deadline (10s, every 15s), so recovery is the earliest
  reliable signal that old tunnels should not be trusted.
- **Two layers** per supervisor loop: discovery (`discovery.go`: which pod and
  pod port right now, with Deployment → ReplicaSet → Pod owner chains and
  selector fallback) and tunneling (`tunnel.go`). Backoff is 1s doubling to 30s,
  reset after a tunnel stayed up for 15s.
- **Intent** is the saved `targetKind`: `pod` (generated name), `statefulpod`
  (stable name), `selector` (Service or workload). A `pod` forward is upgraded
  to `statefulpod` when its controller is a StatefulSet.
- **Status lives in the manager** and is published on
  `portforward:{ctx}:updated` as the full snapshot of the context's enabled
  forwards: `connecting`, `active`, `reconnecting` (with the reason),
  `waiting` (cluster not connected), `target-gone` (removed when klados quits), `failed` (cannot work as
  configured, e.g. a Service without a selector). Disabled forwards are
  `stopped`.
- **A taken local port** (another forward or program holds it) is `failed`
  with the reason, not `reconnecting`: client-go dials the API server before
  it listens, so retrying the tunnel would redial the cluster every backoff.
  The supervisor instead rechecks the port locally with backoff and resumes
  once it is free; Retry rechecks at once.
- **Stopping is prompt**: `client-go`'s dialers send their upgrade request without a
  context, so a dial hanging on a dead network ignored cancellation. The tunnel
  uses its own dialer that binds the request to the tunnel's context, and
  disconnect and shutdown stop all of a context's forwards in parallel.
- **Forwards that want the same local port**, on one cluster or on several: it
  belongs to the first that was started, and the others wait and say whose it is.
  When klados starts, that is the cluster on screen, then the others in the order they
  are listed in. It keeps the port until it is stopped or its cluster is disconnected
  (and 10 s longer, as a changed kubeconfig connects anew), also while its cluster
  cannot be reached, waits for a login, or its pod is gone (`Manager.holderLocked`). A
  port that went to another cluster by itself would have a database client talk to the
  wrong one.
- **A taken port says who has it**, if that can be known: another forward of this
  klados, with its target and cluster, or, on Linux, the program and its process by `/proc` (`holder.go`), but
  not one of another user.
- **An address of its own** (`address`, empty for the loopback ones). Whoever
  offers it asks first when it is one that others reach (`ForwardDraft.Reach`);
  the web app does not offer it.
- **The native client** (`Manager.OnlyWhenAsked`, `docs/NATIVE_PORT_PLAN.md`
  7.10.2) runs beside the desktop app and would fight it for the ports. Its
  forwards are its own, in `session-native.json`; one runs from when the user
  starts it until they stop it, disconnect the cluster or quit, and no start and no
  connect starts one. An outage is no disconnect: the forward comes back with the
  cluster. When klados connects a cluster anew, as its kubeconfig or its TLS
  verification changed, the forward ends too, and the user is told which one and why
  (`Manager.EndContext`); in the other clients it goes on with the new connection. The
  forwards of `config.json` are only shown.
- **A second klados** beside the one that has `config.json`
  (`config.LoadSecond`, `docs/ARCHITECTURE.md`) has all saved forwards off: the
  first one listens on their ports. One that the user starts there runs as
  usual. When the first one ends, `enabled` is again what the file says, and this
  klados does what it does at a start (`AppService.connectClusters`): the clusters
  connected here get their forwards, and the others that have one are connected. A
  second klados removes no forwards when it quits.
- **Off in `klados serve`**: a forward would bind the server's loopback, which
  a remote browser cannot reach. The server creates no manager, so saved
  forwards never start on connect, and the port-forward RPCs refuse changes
  with `CodeUnimplemented` and list nothing.
- **Stop disables** the saved forward; it stays stopped across reconnects and
  restarts until started again. Remove stops it and deletes it.

Known limitations:

- **Pods are re-resolved only when a tunnel drops.** Tilt watches pods; we
  do not yet. A Service or workload forward that landed on a Running but not
  Ready pod (the only candidate at the time) stays there after a Ready pod
  appears, until the tunnel drops. Watching will build on the server-side
  object cache.
- **No per-tunnel liveness check.** A half-open tunnel is caught through the
  cluster health monitor (see recovery above). One that dies while the probe
  keeps passing, which needs the path of the tunnel's connection to fail but not the
  probe's, stays `active` until the kernel times the socket out. client-go
  offers no portable hook to the tunnel's connection: closing that gap means
  a per-OS socket timeout (`TCP_USER_TIMEOUT` on Linux) on both dialers.

## Summary

| Concern | Approach |
|---|---|
| Protocol | Upgrade on pod `portforward` subresource: SPDY, else SPDY in a WebSocket |
| Library | `k8s.io/client-go/tools/portforward` + `internal/podstream` |
| Local port | Pass `0` to auto-assign, read from `GetPorts()` after ready |
| Pod resolution | Extract selector from parent resource, rank matching pods |
| Reconnection | Exponential backoff for every tunnel drop, re-resolve pod each iteration; a gone generated-name pod ends the forward visibly |
| Lifecycle | One goroutine per tunnel, `stopCh`/context bridge, registry with mutex |
| Testing | Inject the tunnel function, test lifecycle logic in isolation |
