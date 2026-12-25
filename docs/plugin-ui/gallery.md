<!-- Written by `mise run docs:plugin-ui`; edit the schema instead. -->

# Gallery

[Contents](README.md). Sections named here are those of [PLUGIN_UI.md](../PLUGIN_UI.md).

What the templates of the [conformance suite](../PLUGIN_UI.md#145-the-conformance-suite) tell the user, case by case: the outline that `klados plugin test` compares and a screen reader reads. `mise run ui:gallery` draws the same models as pictures into `frontend/gallery/out`, wide and narrow, dark and light.

## argo-ui: application

```yaml
# Row 27 of docs/PLUGIN_UI.md, section 12: an Argo CD Application, with the graph
# of what it manages down to the pods.
schema: ui/1.1
slot: detailTab
id: application
label: Argo CD
gvr: argoproj.io.v1alpha1.applications
blocks:
  - fields:
      layout: inline
      items:
        - {label: Sync, value: {badge: "status.?sync.status.orValue('Unknown')"}}
        - {label: Health, value: {badge: "status.?health.status.orValue('Unknown')"}}
        - {label: Revision, value: {text: "status.?sync.revision.orValue('')", mono: true}}
        - {label: Repository, value: {link: spec.source.repoURL}}
  - when: "has(status.operationState)"
    section:
      title: Last operation
      blocks:
        - steps: "[{'label': 'Started', 'detail': ''}, {'label': 'Sync', 'detail': status.operationState.?message.orValue('')}, {'label': 'Finished', 'detail': ''}]"
          current: "status.operationState.phase == 'Running' ? 1 : status.operationState.phase == 'Succeeded' ? 3 : 1"
          failed: "status.operationState.phase in ['Failed', 'Error']"
          item: {label: "${item.label}", detail: "${item.detail}"}
        - fields:
            items:
              - {label: Phase, value: {badge: status.operationState.phase}}
              - {label: Started, value: {time: status.operationState.startedAt}}
  - section:
      title: Managed objects
      blocks:
        - graph:
            source:
              references:
                root: self
                follow: "item.kind == 'Application' ? item.status.?resources.orValue([]).map(r, {'group': r.?group.orValue(''), 'kind': r.kind, 'namespace': r.?namespace.orValue(''), 'name': r.name}) : []"
                owned: [apps.v1.replicasets, core.v1.pods]
            node:
              group: "${item.kind}"
              label: "${item.metadata.name}"
              badge: {badge: "item.kind == 'Pod' ? item.status.phase : item.kind == 'Application' ? item.status.health.status : ''"}
              tone: "item.kind == 'Pod' ? toneOf(item.status.phase) : ''"
  - table:
      title: Resources
      rows: "status.?resources.orValue([])"
      columns:
        - {label: Kind, value: {text: row.kind}}
        - {label: Name, value: {ref: "{'group': row.?group.orValue(''), 'kind': row.kind, 'namespace': row.?namespace.orValue(''), 'name': row.name}"}}
        - {label: Sync, value: {badge: "row.?status.orValue('')"}}
        - {label: Health, value: {badge: "row.?health.status.orValue('')"}}
  - section:
      title: History
      blocks:
        - timeline:
            items: "status.?history.orValue([])"
            item: {time: item.deployedAt, title: "${item.revision}", body: "by ${item.?initiatedBy.username.orValue('automation')}"}
  - actions:
      - id: refresh
        label: Refresh
        patch: {body: "{'metadata': {'annotations': {'argocd.argoproj.io/refresh': 'normal'}}}"}
      - id: sync
        label: Sync
        intent: primary
        patch: {body: "{'operation': {'initiatedBy': {'username': 'klados'}, 'sync': {'revision': status.?sync.revision.orValue('')}}}"}
        confirm: {title: "Sync ${metadata.name}?", preview: true}
```

<details><summary><a href="../../testdata/ui-conformance/models/argo-ui/application/degraded">degraded</a></summary>

```text
detailTab "Argo CD"
  field "Sync": OutOfSync (warn)
  field "Health": Degraded (warn)
  field "Revision": 4f2a9c1
  field "Repository": git.example.com/shop.git <https://git.example.com/shop.git>
  section "Last operation"
    step "Started": done
    step "Sync": done, successfully synced (all tasks run)
    step "Finished": done
    field "Phase": Succeeded (ok)
    field "Started": 2026-12-20T11:40:00Z
  section "Managed objects"
    node "Application shop Degraded (warn)"
      line to "checkout"
      line to "worker"
      line to "checkout"
      line to "checkout"
    node "Deployment checkout"
      line to "checkout-6d5f7c9b8"
      line to "checkout-7c4b9d6f5"
    node "Deployment worker": Does not exist, warn
    node "Service checkout"
    node "Ingress checkout": networking.k8s.io.v1.ingresses is not declared by the plugin (a lookup needs get), warn
    node "ReplicaSet checkout-6d5f7c9b8"
    node "ReplicaSet checkout-7c4b9d6f5"
      line to "checkout-7c4b9d6f5-k2x8p"
      line to "checkout-7c4b9d6f5-zq4lw"
    node "Pod checkout-7c4b9d6f5-k2x8p Running (ok)": ok
    node "Pod checkout-7c4b9d6f5-zq4lw Failed (error)": error
  table "Resources": Kind | Name | Sync | Health
    row: Deployment | checkout | Synced (ok) | Degraded (warn)
    row: Deployment | worker | OutOfSync (warn) | Missing (error)
    row: Service | checkout | Synced (ok) | Healthy (ok)
    row: Ingress | checkout | Synced (ok) | Healthy (ok)
  section "History"
    entry "4f2a9c1": 2026-12-20T11:40:12Z, by ada
    entry "9b01c77": 2026-12-19T09:12:00Z, by automation
  button "Refresh": patch
  button "Sync": patch, asks Sync shop?
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/argo-ui/application/loading">loading</a></summary>

```text
detailTab "Argo CD"
  field "Sync": OutOfSync (warn)
  field "Health": Degraded (warn)
  field "Revision": 4f2a9c1
  field "Repository": git.example.com/shop.git <https://git.example.com/shop.git>
  section "Managed objects"
    node "Application shop Degraded (warn)"
      line to "checkout"
      line to "worker"
      line to "checkout"
      line to "checkout"
    node "Deployment checkout"
    node "Deployment worker"
    node "Service checkout"
    node "Ingress checkout"
  table "Resources": Kind | Name | Sync | Health
    row: Deployment | checkout | Synced (ok) | Degraded (warn)
    row: Deployment | worker | OutOfSync (warn) | Missing (error)
    row: Service | checkout | Synced (ok) | Healthy (ok)
    row: Ingress | checkout | Synced (ok) | Healthy (ok)
  section "History"
  button "Refresh": patch
  button "Sync": patch, asks Sync shop?
  note: Not everything was read yet.
```

</details>

## argo-ui: rollout

```yaml
# Row 28 of docs/PLUGIN_UI.md, section 12: an Argo Rollout, with the tree of its
# revisions.
schema: ui/1.1
slot: detailTab
id: rollout
label: Rollout
gvr: argoproj.io.v1alpha1.rollouts
blocks:
  - when: "has(spec.strategy.canary)"
    steps: spec.strategy.canary.steps
    current: "status.?currentStepIndex.orValue(0)"
    failed: "status.?abort.orValue(false)"
    item: {label: "${has(item.setWeight) ? 'Weight ' + string(item.setWeight) + '%' : has(item.pause) ? 'Pause' : 'Analysis'}"}
  - fields:
      items:
        - {label: Canary weight, value: {meter: {value: "status.?canary.weights.canary.weight.orValue(0)", max: "100"}}}
        - {label: Phase, value: {badge: "status.?phase.orValue('Unknown')"}}
  - section:
      title: Revisions
      blocks:
        - tree:
            source: {ownership: {root: self, kinds: [apps.v1.replicasets, core.v1.pods, argoproj.io.v1alpha1.analysisruns], depth: 2}}
            expandDepth: 2
            node:
              label: "${item.kind == 'ReplicaSet' ? 'Revision ' + item.metadata.annotations['rollout.argoproj.io/revision'] : item.metadata.name}"
              value: {text: "item.kind == 'ReplicaSet' ? plural(item.status.replicas, 'pod') : item.kind == 'Rollout' ? '' : item.status.phase"}
              accessories: [{text: "item.kind == 'ReplicaSet' ? item.?spec.?template.?spec.?containers.orValue([]).map(c, c.image).join(', ') : ''"}]
              tone: "item.kind == 'Pod' ? toneOf(item.status.phase) : ''"
            empty: No revisions
  - actions:
      - id: promote
        label: Promote
        intent: primary
        when: "has(status.pauseConditions)"
        patch: {subresource: status, body: "{'status': {'pauseConditions': null, 'currentStepIndex': status.currentStepIndex + 1}}"}
        confirm: "Go on with the next step of ${metadata.name}?"
      - id: abort
        label: Abort
        intent: danger
        when: "!status.?abort.orValue(false)"
        patch: {subresource: status, body: "{'status': {'abort': true}}"}
        confirm: "Abort the rollout of ${metadata.name}?"
      - id: restart
        label: Restart
        patch: {body: "{'spec': {'restartAt': string(host.now)}}"}
```

<details><summary><a href="../../testdata/ui-conformance/models/argo-ui/rollout/canary">canary</a></summary>

```text
detailTab "Rollout"
  step "Weight 20%": done
  step "Pause": done
  step "Weight 50%": current
  step "Analysis": pending
  step "Weight 100%": pending
  field "Canary weight": 20% 20 / 100
  field "Phase": Paused (warn)
  section "Revisions"
    node "checkout"
      node "Revision 1": 1 pod
        node "checkout-5f6d-abcde": Running, ok
      node "Revision 2": 2 pods
        node "checkout-8c7b-fghij": Running, ok
        node "checkout-8c7b-klmno": Pending, info
      node "checkout-8c7b-2-3": Running
  button "Promote": patch, asks Go on with the next step of checkout?
  button "Abort": patch, asks Abort the rollout of checkout?
  button "Restart": patch
```

</details>

## autoscaler-ui: status

```yaml
# Row 35 of docs/PLUGIN_UI.md, section 12: what cluster-autoscaler (1.30 and later)
# says of itself in a ConfigMap, as YAML in one of its keys.
schema: ui/1.1
slot: page
id: status
label: Cluster autoscaler
icon: scale
tick: 30s
data:
  status:
    lookup: {gvr: core.v1.configmaps, namespace: "'kube-system'", name: "'cluster-autoscaler-status'"}
let:
  text: "data.status.?data.?status.orValue('')"
  # Before 1.30 it is prose.
  now: "let.text.contains('autoscalerStatus:') ? fromYaml(let.text) : {}"
  wide: "let.now.?clusterWide.orValue({})"
  groups: "let.now.?nodeGroups.orValue([])"
  nodes: "let.wide.?health.?nodeCounts.?registered.orValue({})"
  probed: "let.wide.?health.?lastProbeTime.orValue('')"
blocks:
  - when: data.status == null
    emptyState: {icon: scale, title: No cluster-autoscaler, body: "The ConfigMap cluster-autoscaler-status is not in kube-system."}
  - when: "data.status != null && size(let.now) == 0"
    code: let.text
    title: "Its status, which this version does not write as YAML"
  - when: size(let.now) > 0
    group:
      blocks:
        - when: "let.probed != '' && t(let.probed) < host.now - duration('5m')"
          callout: {tone: warn, title: It has not looked at the cluster for a while, body: "It writes its status every few seconds; the last one is from ${time(let.probed)}."}
        - stats:
            items:
              - {label: Health, value: {badge: "let.wide.?health.?status.orValue('Unknown')", tone: "let.wide.?health.?status.orValue('') == 'Healthy' ? 'ok' : 'error'"}}
              - {label: Nodes ready, value: {number: "let.nodes.?ready.orValue(0)"}, sub: "of ${let.nodes.?total.orValue(0)}"}
              - {label: Scaling up, value: {badge: "let.wide.?scaleUp.?status.orValue('')"}}
              - {label: Scaling down, value: {badge: "let.wide.?scaleDown.?status.orValue('')"}}
        - table:
            title: Node groups
            rows: let.groups
            rowKey: row.name
            empty: It manages no node groups
            columns:
              - {label: Name, value: {text: row.name, maxLines: 0}}
              - {label: Health, value: {badge: "row.health.?status.orValue('')", tone: "row.health.?status.orValue('') == 'Healthy' ? 'ok' : 'error'"}}
              - label: Size
                value:
                  meter: {value: row.health.cloudProviderTarget, min: row.health.minSize, max: row.health.maxSize}
                  markers: [{at: "row.health.?nodeCounts.?registered.?ready.orValue(0)", label: ready}]
                  label: "${row.health.cloudProviderTarget} (${row.health.minSize} to ${row.health.maxSize})"
                sortBy: row.health.cloudProviderTarget
              - label: Scaling up
                value:
                  badge: "row.?scaleUp.?status.orValue('')"
                  tone: "row.?scaleUp.?status.orValue('') == 'Backoff' ? 'error' : row.?scaleUp.?status.orValue('') == 'InProgress' ? 'info' : 'neutral'"
              - {label: Why it waits, value: {text: "row.?scaleUp.?backoffInfo.?errorMessage.orValue('')", maxLines: 0}}
        - fields:
            items:
              - {label: Last looked, value: {time: let.probed}}
```

<details><summary><a href="../../testdata/ui-conformance/models/autoscaler-ui/status/before-1.30">before-1.30</a></summary>

```text
page "Cluster autoscaler"
  code "Its status, which this version does not write as YAML": text
    | Cluster-autoscaler status at 2026-12-20 11:59:50.1 +0000 UTC:
    | Cluster-wide:
    |   Health:      Healthy (ready=8 unready=0)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/autoscaler-ui/status/loading">loading</a></summary>

```text
page "Cluster autoscaler"
  emptyState: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/autoscaler-ui/status/no-permission">no-permission</a></summary>

```text
page "Cluster autoscaler"
  emptyState: error: data source status failed: configmaps "cluster-autoscaler-status" is forbidden: User "dev" cannot get resource "configmaps" in API group "" in the namespace "kube-system"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/autoscaler-ui/status/not-there">not-there</a></summary>

```text
page "Cluster autoscaler"
  empty "No cluster-autoscaler": The ConfigMap cluster-autoscaler-status is not in kube-system.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/autoscaler-ui/status/scaling">scaling</a></summary>

```text
page "Cluster autoscaler"
  field "Health": Healthy (ok)
  field "Nodes ready": 8, of 9
  field "Scaling up": InProgress (info)
  field "Scaling down": NoCandidates
  table "Node groups": Name | Health | Size | Scaling up | Why it waits
    row: general | Healthy (ok) | 43% 6 (3 to 10) | InProgress (info) | —
    row: gpu | Unhealthy (error) | 100% 5 (0 to 5) (error) | Backoff (error) | Instance quota of the region is used up
  field "Last looked": 2026-12-20T11:59:50Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/autoscaler-ui/status/stuck">stuck</a></summary>

```text
page "Cluster autoscaler"
  callout "It has not looked at the cluster for a while": warn, It writes its status every few seconds; the last one is from 2 hours ago.
  field "Health": Healthy (ok)
  field "Nodes ready": 8, of 9
  field "Scaling up": InProgress (info)
  field "Scaling down": NoCandidates
  table "Node groups": Name | Health | Size | Scaling up | Why it waits
    row: general | Healthy (ok) | 43% 6 (3 to 10) | InProgress (info) | —
    row: gpu | Unhealthy (error) | 100% 5 (0 to 5) (error) | Backoff (error) | Instance quota of the region is used up
  field "Last looked": 2026-12-20T09:12:00Z
```

</details>

## cert-manager-ui: certificate-status

```yaml
# The experiment's cert-manager Certificate tab (spikes/pluginui/plugins/
# cert-manager-ui/ui/certificate.yaml), ported to ui/1.0: helpers replace the
# hand-written readiness, lifetime and issuer expressions, the lifetime bar
# runs on the renderer's clock (timeRange), and Renew is a declarative
# status patch instead of a Wasm command. The enricher still writes
# plugins.certManagerUi.{state, message}.
schema: ui/1.0
slot: detailTab
id: certificate-status
label: Certificate
gvr: cert-manager.io.v1.certificates
tick: 1m
blocks:
  - fields:
      layout: inline
      items:
        - label: State
          value:
            badge: plugins.certManagerUi.state
            tone: "{'Issuing': 'info'}[?plugins.certManagerUi.state].orValue(toneOf(plugins.certManagerUi.state))"
            tooltip: plugins.certManagerUi.message
        - label: Expires
          value: {time: status.notAfter}
        - label: Renews
          value: {time: status.renewalTime}
        - label: Revision
          value: {number: "status.?revision.orValue(0)"}
  - when: "isTrue(self, 'Issuing')"
    text: "Issuing: ${condition(self, 'Issuing').?message.orValue('a new certificate is being issued')}"
    tone: info
  - section:
      title: Validity
      blocks:
        - fields:
            items:
              - label: Not before
                value: {time: status.notBefore, format: both}
              - label: Not after
                value: {time: status.notAfter, format: both}
              - label: Renewal time
                value: {time: status.renewalTime, format: both}
              - label: Lifetime used
                when: "has(status.notBefore) && has(status.notAfter)"
                value:
                  timeRange: {start: status.notBefore, end: status.notAfter}
                  tone: "t(status.renewalTime) < host.now ? 'warn' : 'ok'"
  - section:
      title: Spec
      blocks:
        - fields:
            items:
              - label: Common name
                when: "has(spec.commonName)"
                value: {text: spec.commonName}
              - label: DNS names
                value: {chips: "spec.?dnsNames.orValue([])"}
              - label: Secret
                value: {ref: "ref('core.v1.secrets', metadata.namespace, spec.secretName)"}
              - label: Issuer
                value: {ref: "refOf(spec.issuerRef, metadata.namespace)", showKind: true}
              - label: Private key
                value:
                  text: >-
                    spec.?privateKey.?algorithm.orValue('RSA') + ' ' + string(spec.?privateKey.?size.orValue(2048))
                    + ', rotation ' + spec.?privateKey.?rotationPolicy.orValue('Always')
              - label: Duration
                value: {duration: "spec.?duration.orValue('2160h')"}
  - conditions: "status.?conditions.orValue([])"
    polarity: {Issuing: neutral}
  - actions:
      - id: renew
        label: Renew
        intent: primary
        patch:
          type: json
          subresource: status
          body: >-
            [{'op': 'add', 'path': '/status/conditions/-', 'value': {'type': 'Issuing', 'status': 'True',
            'reason': 'ManuallyTriggered', 'message': 'Certificate re-issuance manually triggered',
            'lastTransitionTime': string(host.now)}}]
        confirm: >-
          Renew certificate ${metadata.name}? cert-manager issues a new
          certificate now and replaces the one in Secret ${spec.secretName}.
        disabledWhen: "isTrue(self, 'Issuing')"
        disabledReason: A renewal is already in progress
      - id: open-secret
        label: Open Secret
        open: "ref('core.v1.secrets', metadata.namespace, spec.secretName)"
      - id: copy-dns
        label: Copy DNS names
        copy: "spec.?dnsNames.orValue([]).join('\\n')"
        when: "size(spec.?dnsNames.orValue([])) > 0"
```

<details><summary><a href="../../testdata/ui-conformance/models/cert-manager-ui/certificate-status/issuing">issuing</a></summary>

```text
detailTab "Certificate"
  field "State": Issuing (info) {Renewing certificate}
  field "Expires": 2027-01-14T12:00:00Z
  field "Renews": 2026-12-15T12:00:00Z
  field "Revision": 3
  text: Issuing: Renewing certificate as renewal was scheduled at 2026-12-15T12:00:00Z
  section "Validity"
    field "Not before": 2026-10-16T12:00:00Z
    field "Not after": 2027-01-14T12:00:00Z
    field "Renewal time": 2026-12-15T12:00:00Z
    field "Lifetime used": 2026-10-16T12:00:00Z to 2027-01-14T12:00:00Z (warn)
  section "Spec"
    field "Common name": shop.example.com
    field "DNS names": [shop.example.com] [www.shop.example.com] [api.shop.example.com]
    field "Secret": shop-tls
    field "Issuer": ClusterIssuer/letsencrypt-prod
    field "Private key": ECDSA 256, rotation Always
    field "Duration": 90d
  condition "Ready": True, Ready, Certificate is up to date and has not expired, 2026-10-16T12:00:05Z
  condition "Issuing": True, Renewing, Renewing certificate as renewal was scheduled at 2026-12-15T12:00:00Z, 2026-12-15T12:00:00Z
  button "Renew": patch, disabled A renewal is already in progress, asks Renew certificate shop-tls? cert-manager issues a new certificate now and replaces the one in Secret shop-tls.
  button "Open Secret": open
  button "Copy DNS names": copy
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/cert-manager-ui/certificate-status/missing-fields">missing-fields</a></summary>

```text
detailTab "Certificate"
  field "State": Ready (ok) {Certificate is up to date and has not expired}
  field "Expires": —
  field "Renews": —
  field "Revision": 0
  section "Validity"
    field "Not before": —
    field "Not after": —
    field "Renewal time": —
  section "Spec"
    field "DNS names": —
    field "Secret": shop-tls
    field "Issuer": ClusterIssuer/letsencrypt-prod
    field "Private key": RSA 2048, rotation Always
    field "Duration": 90d
  button "Renew": patch, asks Renew certificate shop-tls? cert-manager issues a new certificate now and replaces the one in Secret shop-tls.
  button "Open Secret": open
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/cert-manager-ui/certificate-status/read-only">read-only</a></summary>

```text
detailTab "Certificate"
  read-only: Read-only mode is on for prod
  field "State": Ready (ok) {Certificate is up to date and has not expired}
  field "Expires": 2027-01-14T12:00:00Z
  field "Renews": 2026-12-15T12:00:00Z
  field "Revision": 3
  section "Validity"
    field "Not before": 2026-10-16T12:00:00Z
    field "Not after": 2027-01-14T12:00:00Z
    field "Renewal time": 2026-12-15T12:00:00Z
    field "Lifetime used": 2026-10-16T12:00:00Z to 2027-01-14T12:00:00Z (warn)
  section "Spec"
    field "Common name": shop.example.com
    field "DNS names": [shop.example.com] [www.shop.example.com] [api.shop.example.com]
    field "Secret": shop-tls
    field "Issuer": ClusterIssuer/letsencrypt-prod
    field "Private key": ECDSA 256, rotation Always
    field "Duration": 90d
  condition "Ready": True, Ready, Certificate is up to date and has not expired, 2026-10-16T12:00:05Z
  button "Renew": patch, disabled Read-only mode is on for prod, asks Renew certificate shop-tls? cert-manager issues a new certificate now and replaces the one in Secret shop-tls.
  button "Open Secret": open
  button "Copy DNS names": copy
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/cert-manager-ui/certificate-status/ready">ready</a></summary>

```text
detailTab "Certificate"
  field "State": Ready (ok) {Certificate is up to date and has not expired}
  field "Expires": 2027-01-14T12:00:00Z
  field "Renews": 2026-12-15T12:00:00Z
  field "Revision": 3
  section "Validity"
    field "Not before": 2026-10-16T12:00:00Z
    field "Not after": 2027-01-14T12:00:00Z
    field "Renewal time": 2026-12-15T12:00:00Z
    field "Lifetime used": 2026-10-16T12:00:00Z to 2027-01-14T12:00:00Z (warn)
  section "Spec"
    field "Common name": shop.example.com
    field "DNS names": [shop.example.com] [www.shop.example.com] [api.shop.example.com]
    field "Secret": shop-tls
    field "Issuer": ClusterIssuer/letsencrypt-prod
    field "Private key": ECDSA 256, rotation Always
    field "Duration": 90d
  condition "Ready": True, Ready, Certificate is up to date and has not expired, 2026-10-16T12:00:05Z
  button "Renew": patch, asks Renew certificate shop-tls? cert-manager issues a new certificate now and replaces the one in Secret shop-tls.
  button "Open Secret": open
  button "Copy DNS names": copy
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/cert-manager-ui/certificate-status/stale-output">stale-output</a></summary>

```text
detailTab "Certificate"
  field "State": Ready (ok) (out of date) {Certificate is up to date and has not expired}
  field "Expires": 2027-01-14T12:00:00Z
  field "Renews": 2026-12-15T12:00:00Z
  field "Revision": 3
  section "Validity"
    field "Not before": 2026-10-16T12:00:00Z
    field "Not after": 2027-01-14T12:00:00Z
    field "Renewal time": 2026-12-15T12:00:00Z
    field "Lifetime used": 2026-10-16T12:00:00Z to 2027-01-14T12:00:00Z (warn)
  section "Spec"
    field "Common name": shop.example.com
    field "DNS names": [shop.example.com] [www.shop.example.com] [api.shop.example.com]
    field "Secret": shop-tls
    field "Issuer": ClusterIssuer/letsencrypt-prod
    field "Private key": ECDSA 256, rotation Always
    field "Duration": 90d
  condition "Ready": True, Ready, Certificate is up to date and has not expired, 2026-10-16T12:00:05Z
  button "Renew": patch, asks Renew certificate shop-tls? cert-manager issues a new certificate now and replaces the one in Secret shop-tls.
  button "Open Secret": open
  button "Copy DNS names": copy
```

</details>

## cert-manager-ui: chain

```yaml
# Row 25 of docs/PLUGIN_UI.md, section 12: what issues a Certificate, as
# "cmctl status certificate" tells it.
schema: ui/1.1
slot: detailTab
id: chain
label: Issuing
gvr: cert-manager.io.v1.certificates
data:
  requests:
    lookupAll: {gvr: cert-manager.io.v1.certificaterequests, namespace: metadata.namespace, ownerUid: metadata.uid}
  orders:
    lookupAll: {gvr: acme.cert-manager.io.v1.orders, namespace: metadata.namespace, filter: "item.metadata.?ownerReferences.orValue([]).exists(o, o.uid in args.of)"}
    args: {of: "data.requests.map(r, r.metadata.uid)"}
  challenges:
    lookupAll: {gvr: acme.cert-manager.io.v1.challenges, namespace: metadata.namespace, filter: "item.metadata.?ownerReferences.orValue([]).exists(o, o.uid in args.of)"}
    args: {of: "data.orders.map(o, o.metadata.uid)"}
  x509: {fn: x509, args: {namespace: metadata.namespace, secret: spec.secretName}}
blocks:
  - when: "conditionStatus(self, 'Ready') != 'True'"
    callout:
      tone: "isTrue(self, 'Issuing') ? 'info' : 'error'"
      title: "${isTrue(self, 'Issuing') ? 'A certificate is being issued' : 'There is no valid certificate'}"
      body: "${condition(self, 'Ready').?message.orValue('cert-manager has not looked at it yet')}"
  - when: "data.challenges.exists(c, c.status.?reason.orValue('') != '')"
    table:
      title: What the challenges wait for
      rows: "data.challenges.filter(c, c.status.?state.orValue('') != 'valid')"
      columns:
        - {label: Domain, value: {text: row.spec.dnsName, maxLines: 0}}
        - {label: Type, value: {badge: row.spec.type, tone: neutral}}
        - {label: State, value: {badge: "row.status.?state.orValue('pending')", tone: "row.status.?state.orValue('') in ['invalid', 'expired', 'errored'] ? 'error' : 'info'"}}
        - {label: Reason, value: {text: "row.status.?reason.orValue('')", maxLines: 0}}
      onRowClick: {label: Open the challenge, open: "ref('acme.cert-manager.io.v1.challenges', row.metadata.namespace, row.metadata.name)"}
  - section:
      title: Chain
      blocks:
        - tree:
            source:
              ownership:
                root: self
                kinds: [cert-manager.io.v1.certificaterequests, acme.cert-manager.io.v1.orders, acme.cert-manager.io.v1.challenges]
            expandDepth: 4
            node:
              label: "${item.kind} ${item.metadata.name}"
              value:
                badge: >-
                  item.kind in ['Order', 'Challenge'] ? item.?status.?state.orValue('pending')
                  : isTrue(item, 'Issuing') ? 'Issuing' : isTrue(item, 'Ready') ? 'Ready' : condition(item, 'Ready').?reason.orValue('Pending')
                tone: >-
                  isTrue(item, 'Ready') || item.?status.?state.orValue('') in ['valid', 'ready'] ? 'ok'
                  : item.?status.?state.orValue('') in ['invalid', 'errored', 'expired'] || condition(item, 'Ready').?reason.orValue('') in ['Failed', 'Denied'] ? 'error' : 'info'
              accessories: [{text: "item.?status.?reason.orValue('')", maxLines: 0}]
            empty: Nothing was requested yet
  - events: {ownedBy: self, kinds: [cert-manager.io.v1.certificaterequests, acme.cert-manager.io.v1.orders, acme.cert-manager.io.v1.challenges], compact: true, limit: 8}
  - repeat: data.requests
    as: request
    key: request.metadata.name
    empty: No CertificateRequest belongs to this Certificate
    blocks:
      - card:
          title: "${request.metadata.name}"
          subtitle: "Revision ${request.metadata.?annotations['cert-manager.io/certificate-revision'].orValue('?')}"
          collapsible: true
          onClick: {label: Open, open: "ref('cert-manager.io.v1.certificaterequests', request.metadata.namespace, request.metadata.name)"}
          blocks:
            - conditions: "request.?status.?conditions.orValue([])"
  - section:
      title: What the Secret holds
      blocks:
        - when: "sources.x509.state == 'ready' && data.x509 == null"
          text: "The Secret ${spec.secretName} has no certificate yet"
        - when: data.x509 != null
          fields:
            items:
              - {label: Secret, value: {ref: "ref('core.v1.secrets', metadata.namespace, spec.secretName)"}}
              - {label: Subject, value: {text: data.x509.subject, maxLines: 0}}
              - {label: Issued by, value: {text: data.x509.issuer, maxLines: 0}}
              - {label: Serial number, value: {text: data.x509.serial, mono: true}}
              - {label: Names, value: {chips: data.x509.dnsNames}}
              - {label: Expires, value: {time: data.x509.notAfter, format: both}}
```

<details><summary><a href="../../testdata/ui-conformance/models/cert-manager-ui/chain/issued">issued</a></summary>

```text
detailTab "Issuing"
  section "Chain"
    node "Certificate shop-tls": Ready (ok)
  events: of shop-tls and what it owns
  empty: No CertificateRequest belongs to this Certificate
  section "What the Secret holds"
    field "Secret": shop-tls
    field "Subject": CN=shop.example.com
    field "Issued by": CN=R11,O=Let's Encrypt,C=US
    field "Serial number": 04:9a:be:11:77
    field "Names": [shop.example.com] [www.shop.example.com] [api.shop.example.com]
    field "Expires": 2027-01-14T12:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/cert-manager-ui/chain/issuing">issuing</a></summary>

```text
detailTab "Issuing"
  callout "A certificate is being issued": info, Issuing certificate as Secret does not exist
  table "What the challenges wait for": Domain | Type | State | Reason
    row: www.shop.example.com | HTTP-01 | pending (info) | Waiting for HTTP-01 challenge propagation: failed to perform self check GET request 'http://www.shop.example.com/.well-known/acme-challenge/x': dial tcp: lookup www.shop.example.com: no such host
      button "Open the challenge": open
  section "Chain"
    node "Certificate shop-tls": Issuing (info)
      node "CertificateRequest shop-tls-4": Pending (info)
        node "Order shop-tls-4-1234567890": pending (info)
          node "Challenge shop-tls-4-1234567890-1": valid (ok), Successfully authorized domain
          node "Challenge shop-tls-4-1234567890-2": pending (info), Waiting for HTTP-01 challenge propagation: failed to perform self check GET request 'http://www.shop.example.com/.well-known/acme-challenge/x': dial tcp: lookup www.shop.example.com: no such host
  events: of shop-tls and what it owns
  card "shop-tls-4": Revision 4
    button "Open": open
    condition "Approved": True, cert-manager.io, Certificate request has been approved by cert-manager.io, 2026-12-20T11:40:00Z
    condition "Ready": False, Pending, Waiting on certificate issuance from order shop/shop-tls-4-1234567890: "pending", 2026-12-20T11:40:00Z
  section "What the Secret holds"
    text: The Secret shop-tls has no certificate yet
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/cert-manager-ui/chain/loading">loading</a></summary>

```text
detailTab "Issuing"
  table: loading
  section "Chain"
    node "Certificate shop-tls": Ready (ok)
  events: of shop-tls and what it owns
  repeat: loading
  section "What the Secret holds"
    fields: loading
  note: Not everything was read yet.
```

</details>

## core-ui: deployment

```yaml
# Row 12 of docs/PLUGIN_UI.md, section 12: a Deployment. A rollback puts back the
# pod template of the ReplicaSet before the present one, as kubectl does.
schema: ui/1.1
slot: detailTab
id: deployment
label: Deployment
gvr: apps.v1.deployments
data:
  replicasets:
    lookupAll: {gvr: apps.v1.replicasets, namespace: metadata.namespace, ownerUid: metadata.uid}
let:
  paused: spec.?paused.orValue(false)
  wanted: spec.?replicas.orValue(1)
  ready: status.?readyReplicas.orValue(0)
  revision: "int(metadata.?annotations['deployment.kubernetes.io/revision'].orValue('0'))"
  earlier: "data.replicasets.map(r, int(r.metadata.?annotations['deployment.kubernetes.io/revision'].orValue('0'))).filter(n, n < let.revision)"
  target: "size(let.earlier) > 0 ? string(math.greatest(let.earlier)) : ''"
  before: "data.replicasets.filter(r, r.metadata.?annotations['deployment.kubernetes.io/revision'].orValue('') == let.target)[?0]"
blocks:
  - when: let.paused
    callout: {tone: warn, title: Rollouts are paused, body: Changes of the pod template wait until you resume.}
  - stats:
      items:
        - {label: Ready, value: {number: let.ready}, sub: "of ${let.wanted}", tone: "let.ready >= let.wanted ? 'ok' : 'error'"}
        - {label: Up to date, value: {number: "status.?updatedReplicas.orValue(0)"}}
        - {label: Available, value: {number: "status.?availableReplicas.orValue(0)"}}
        - {label: Revision, value: {number: let.revision}}
  - fields:
      items:
        - {label: Selector, value: {labels: "spec.selector.?matchLabels.orValue({})", filterLink: false}}
        - {label: Strategy, value: "spec.?strategy.type.orValue('RollingUpdate')"}
        - {label: Max unavailable, value: spec.strategy.rollingUpdate.maxUnavailable, when: has(spec.strategy.rollingUpdate)}
        - {label: Max surge, value: spec.strategy.rollingUpdate.maxSurge, when: has(spec.strategy.rollingUpdate)}
        - {label: Images, value: {chips: "spec.template.spec.containers.map(c, c.image)"}}
  - actions:
      - id: scale
        label: Scale
        icon: gauge
        dialog: scale
      - id: restart
        label: Restart
        icon: refresh-cw
        disabledWhen: let.paused
        disabledReason: Rollouts are paused
        patch: {body: "{'spec': {'template': {'metadata': {'annotations': {'kubectl.kubernetes.io/restartedAt': string(host.now)}}}}}"}
        confirm: "Replace the pods of ${metadata.name}, a few at a time?"
      - id: pause
        label: Pause
        when: "!let.paused"
        patch: {body: "{'spec': {'paused': true}}"}
      - id: resume
        label: Resume
        intent: primary
        when: let.paused
        patch: {body: "{'spec': {'paused': null}}"}
      - id: rollback
        label: Roll back
        intent: danger
        disabledWhen: "sources.replicasets.state != 'ready' || !let.before.hasValue()"
        disabledReason: "${sources.replicasets.state == 'ready' ? 'There is no earlier revision' : 'The revisions are not known'}"
        patch:
          type: json
          body: >-
            [{'op': 'replace', 'path': '/spec/template', 'value': {
              'metadata': {
                'labels': let.before.value().spec.template.metadata.labels.transformMap(k, v, k != 'pod-template-hash', v),
                'annotations': let.before.value().spec.template.metadata.?annotations.orValue({})},
              'spec': let.before.value().spec.template.spec}}]
        confirm:
          title: "Roll ${metadata.name} back to revision ${let.target}?"
          body: "Its pods will run ${let.before.value().spec.template.spec.containers.map(c, c.image).join(', ')}."
          preview: true
  - table:
      title: Revisions
      rows: data.replicasets
      defaultSort: {column: revision, desc: true}
      rowKey: row.metadata.uid
      empty: No ReplicaSet belongs to this Deployment
      columns:
        - {label: Revision, value: {number: "int(row.metadata.?annotations['deployment.kubernetes.io/revision'].orValue('0'))"}, align: start}
        - {label: ReplicaSet, value: {ref: "ref('apps.v1.replicasets', row.metadata.namespace, row.metadata.name)"}}
        - {label: Images, value: {text: "row.spec.template.spec.containers.map(c, c.image)", mono: true, maxLines: 0}}
        - {label: Pods, value: {number: "row.status.?replicas.orValue(0)"}}
        - {label: Age, value: {time: row.metadata.creationTimestamp}}
  - tabs:
      - {id: conditions, label: Conditions, blocks: [{conditions: null}]}
      - id: logs
        label: Logs
        blocks:
          - logs: {selector: {namespace: metadata.namespace, labels: "spec.selector.?matchLabels.orValue({})"}}
      - {id: events, label: Events, blocks: [{events: {ownedBy: self, kinds: [apps.v1.replicasets, core.v1.pods]}}]}
      - id: usage
        label: Usage
        blocks:
          - chart: {series: [{label: CPU, usage: cpu}]}
          - chart: {series: [{label: Memory, usage: memory}]}
dialogs:
  scale:
    title: "Scale ${metadata.name}"
    size: s
    form:
      inputs:
        - {id: replicas, label: Replicas, type: number, min: 0, max: 1000, required: true, default: "spec.?replicas.orValue(1)", help: "${let.ready} are ready now"}
    submit:
      label: Scale
      patch: {subresource: scale, body: "{'spec': {'replicas': input.replicas}}"}
      onSuccess: {toast: "${metadata.name} goes to ${input.replicas} replicas"}
```

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/deployment/loading">loading</a></summary>

```text
detailTab "Deployment"
  field "Ready": 3, of 4, error
  field "Up to date": 2
  field "Available": 3
  field "Revision": 7
  field "Selector": app=web tier=frontend
  field "Strategy": RollingUpdate
  field "Max unavailable": 0
  field "Max surge": 25%
  field "Images": [registry.example.com/shop/web:4.3.0]
  button "Scale": dialog
  button "Restart": patch, asks Replace the pods of web, a few at a time?
  button "Pause": patch
  button "Roll back": patch, disabled, loading
  table: loading
  tab "Conditions": open
    condition "Available": True, MinimumReplicasAvailable, Deployment has minimum availability., 2026-12-19T09:00:00Z
    condition "Progressing": True, ReplicaSetUpdated, ReplicaSet "web-7d4b9c6f5d" is progressing., 2026-12-19T09:00:00Z
    condition "ReplicaFailure": True, FailedCreate, pods "web-7d4b9c6f5d-" is forbidden: exceeded quota: compute, requested: limits.memory=2Gi, used: limits.memory=7Gi, limited: limits.memory=8Gi, 2026-12-19T09:00:00Z
  tab "Logs"
  tab "Events"
  tab "Usage"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/deployment/no-permission">no-permission</a></summary>

```text
detailTab "Deployment"
  field "Ready": 3, of 4, error
  field "Up to date": 2
  field "Available": 3
  field "Revision": 7
  field "Selector": app=web tier=frontend
  field "Strategy": RollingUpdate
  field "Max unavailable": 0
  field "Max surge": 25%
  field "Images": [registry.example.com/shop/web:4.3.0]
  button "Scale": dialog
  button "Restart": patch, asks Replace the pods of web, a few at a time?
  button "Pause": patch
  button "Roll back": patch, disabled data source replicasets failed: replicasets.apps is forbidden: User "dev" cannot list resource "replicasets" in API group "apps" in the namespace "shop", error: data source replicasets failed: replicasets.apps is forbidden: User "dev" cannot list resource "replicasets" in API group "apps" in the namespace "shop"
  table: error: data source replicasets failed: replicasets.apps is forbidden: User "dev" cannot list resource "replicasets" in API group "apps" in the namespace "shop"
  tab "Conditions": open
    condition "Available": True, MinimumReplicasAvailable, Deployment has minimum availability., 2026-12-19T09:00:00Z
    condition "Progressing": True, ReplicaSetUpdated, ReplicaSet "web-7d4b9c6f5d" is progressing., 2026-12-19T09:00:00Z
    condition "ReplicaFailure": True, FailedCreate, pods "web-7d4b9c6f5d-" is forbidden: exceeded quota: compute, requested: limits.memory=2Gi, used: limits.memory=7Gi, limited: limits.memory=8Gi, 2026-12-19T09:00:00Z
  tab "Logs"
  tab "Events"
  tab "Usage"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/deployment/paused">paused</a></summary>

```text
detailTab "Deployment"
  callout "Rollouts are paused": warn, Changes of the pod template wait until you resume.
  field "Ready": 3, of 4, error
  field "Up to date": 2
  field "Available": 3
  field "Revision": 7
  field "Selector": app=web tier=frontend
  field "Strategy": RollingUpdate
  field "Max unavailable": 0
  field "Max surge": 25%
  field "Images": [registry.example.com/shop/web:4.3.0]
  button "Scale": dialog
  button "Restart": patch, disabled Rollouts are paused, asks Replace the pods of web, a few at a time?
  button "Resume": patch
  button "Roll back": patch, asks Roll web back to revision 5?
  table "Revisions": Revision | ReplicaSet | Images | Pods | Age
    row: 7 | web-7d4b9c6f5d | registry.example.com/shop/web:4.3.0 | 2 | 2026-12-20T11:40:00Z
    row: 5 | web-5c8d6b7f49 | registry.example.com/shop/web:4.2.0 | 3 | 2026-12-12T09:00:00Z
  tab "Conditions": open
    condition "Available": True, MinimumReplicasAvailable, Deployment has minimum availability., 2026-12-19T09:00:00Z
    condition "Progressing": True, ReplicaSetUpdated, ReplicaSet "web-7d4b9c6f5d" is progressing., 2026-12-19T09:00:00Z
    condition "ReplicaFailure": True, FailedCreate, pods "web-7d4b9c6f5d-" is forbidden: exceeded quota: compute, requested: limits.memory=2Gi, used: limits.memory=7Gi, limited: limits.memory=8Gi, 2026-12-19T09:00:00Z
  tab "Logs"
  tab "Events"
  tab "Usage"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/deployment/rollout">rollout</a></summary>

```text
detailTab "Deployment"
  field "Ready": 3, of 4, error
  field "Up to date": 2
  field "Available": 3
  field "Revision": 7
  field "Selector": app=web tier=frontend
  field "Strategy": RollingUpdate
  field "Max unavailable": 0
  field "Max surge": 25%
  field "Images": [registry.example.com/shop/web:4.3.0]
  button "Scale": dialog
  button "Restart": patch, asks Replace the pods of web, a few at a time?
  button "Pause": patch
  button "Roll back": patch, asks Roll web back to revision 5?
  table "Revisions": Revision | ReplicaSet | Images | Pods | Age
    row: 7 | web-7d4b9c6f5d | registry.example.com/shop/web:4.3.0 | 2 | 2026-12-20T11:40:00Z
    row: 5 | web-5c8d6b7f49 | registry.example.com/shop/web:4.2.0 | 3 | 2026-12-12T09:00:00Z
  tab "Conditions": open
    condition "Available": True, MinimumReplicasAvailable, Deployment has minimum availability., 2026-12-19T09:00:00Z
    condition "Progressing": True, ReplicaSetUpdated, ReplicaSet "web-7d4b9c6f5d" is progressing., 2026-12-19T09:00:00Z
    condition "ReplicaFailure": True, FailedCreate, pods "web-7d4b9c6f5d-" is forbidden: exceeded quota: compute, requested: limits.memory=2Gi, used: limits.memory=7Gi, limited: limits.memory=8Gi, 2026-12-19T09:00:00Z
  tab "Logs"
  tab "Events"
  tab "Usage"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/deployment/scale">scale</a></summary>

```text
detailTab "Deployment"
  dialog "Scale web"
    input "Replicas": number, 4, required, 3 are ready now
    button "Scale": patch
```

</details>

## core-ui: events

```yaml
# Row 23 of docs/PLUGIN_UI.md, section 12: a page of what happens in the cluster. It
# shows events of the kinds that it names, each of which the plugin may list.
schema: ui/1.1
slot: page
id: events
label: Events
icon: bell
blocks:
  - events:
      kinds: [core.v1.pods, core.v1.nodes, core.v1.persistentvolumeclaims, apps.v1.deployments, apps.v1.replicasets]
      namespaces: host.namespaces
      limit: 500
```

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/events/busy">busy</a></summary>

```text
page "Events"
  events: of 5 kinds
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/events/loading">loading</a></summary>

```text
page "Events"
  events: loading
```

</details>

## core-ui: instance

```yaml
# Row 18 of docs/PLUGIN_UI.md, section 12: an object of any kind.
schema: ui/1.0
slot: detailTab
id: instance
label: Everything
gvr: "*"
let:
  applied: "metadata.?annotations['kubectl.kubernetes.io/last-applied-configuration'].orValue('')"
blocks:
  - overview: {}
  - when: "size(self.?status.?conditions.orValue([])) > 0"
    conditions: self.status.conditions
  - when: "let.applied != '' && fromJson(let.applied)[?'spec'] != self[?'spec']"
    section:
      title: Changed since it was applied
      blocks:
        - diff:
            left: "fromJson(let.applied)[?'spec'].orValue({})"
            right: "self.?spec.orValue({})"
          leftLabel: Last applied
          rightLabel: Live
  - tabs:
      - {id: metadata, label: Metadata, blocks: [{metadata: {}}]}
      - {id: related, label: Related, blocks: [{related: {}}]}
      - {id: events, label: Events, blocks: [{events: {}}]}
      - {id: yaml, label: YAML, blocks: [{yaml: {}}]}
```

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/instance/drift">drift</a></summary>

```text
detailTab "Everything"
  overview: of Widget shop/gadget
  section "Changed since it was applied"
    diff: Last applied → Live
      before
        | size: 5
      after
        | size: 3
  tab "Metadata": open
    metadata: of Widget shop/gadget
  tab "Related"
  tab "Events"
  tab "YAML"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/instance/widget">widget</a></summary>

```text
detailTab "Everything"
  overview: of Widget shop/gadget
  condition "Ready": True, AllGood, every part is in place, 2026-12-19T09:00:00Z
  condition "Synced": False, ApplyFailed, part 7 was refused by the admission webhook: the label owner is missing, 2026-12-19T09:00:00Z
  condition "Stalled": Unknown, 2026-12-19T09:00:00Z
  tab "Metadata": open
    metadata: of Widget shop/gadget
  tab "Related"
  tab "Events"
  tab "YAML"
```

</details>

## core-ui: node

```yaml
# Row 13 of docs/PLUGIN_UI.md, section 12: a Node. Draining it is an operation of
# klados (6.3.1), whose panel is a case of klados' own (klados/drain).
schema: ui/1.1
slot: detailTab
id: node
label: Node
gvr: core.v1.nodes
views:
  pods:
    gvr: core.v1.pods
    namespaces: "[]"
    filter: "spec.?nodeName.orValue('') == args.node && !(status.?phase.orValue('') in ['Succeeded', 'Failed'])"
    args: {node: metadata.name}
    sums:
      cpu: "spec.containers.sumBy(c, cores(c.?resources.?requests.?cpu.orValue('0')))"
      memory: "spec.containers.sumBy(c, double(byteCount(c.?resources.?requests.?memory.orValue('0'))))"
let:
  cordoned: spec.?unschedulable.orValue(false)
  room: status.?allocatable.orValue({})
blocks:
  - when: let.cordoned
    callout:
      tone: warn
      title: Cordoned
      body: No new pods are scheduled here.
  - when: "views.pods.state == 'forbidden'"
    text: What its pods ask for is not known, as you may not list the pods of all namespaces.
  - when: "views.pods.state != 'forbidden'"
    fields:
      layout: stack
      items:
        - {label: CPU requested, value: {meter: {value: views.pods.sums.cpu, max: let.room.cpu}, unit: cpu}}
        - {label: Memory requested, value: {meter: {value: views.pods.sums.memory, max: let.room.memory}, unit: bytes}}
        - {label: Pods, value: {meter: {value: views.pods.count, max: let.room.pods}, unit: count}}
  - table:
      title: Capacity
      rows: "status.?capacity.orValue({}).transformList(k, v, {'name': k, 'capacity': v, 'allocatable': let.room[?k].orValue('0'), 'unit': k == 'cpu' ? 'cpu' : k == 'memory' || k.endsWith('storage') || k.startsWith('hugepages-') ? 'bytes' : 'count'})"
      columns:
        - {label: Resource, value: {text: row.name, mono: true, maxLines: 0}}
        - {label: Allocatable, value: {quantity: row.allocatable, unit: row.unit}}
        - {label: Capacity, value: {quantity: row.capacity, unit: row.unit}}
  - table:
      title: Taints
      rows: spec.?taints.orValue([])
      empty: No taints
      columns:
        - {label: Key, value: {text: row.key, mono: true, maxLines: 0}}
        - {label: Value, value: {text: "row.?value.orValue('')"}}
        - {label: Effect, value: {badge: row.effect, tone: "row.effect == 'NoExecute' ? 'error' : 'warn'"}}
  - conditions: null
    polarity: {KernelDeadlock: negative, ReadonlyFilesystem: negative} # of node-problem-detector
  - chart: {kind: area, series: [{label: CPU, usage: cpu}], markers: [{label: allocatable, value: let.room.cpu, tone: warn}]}
  - events: {compact: true}
  - actions:
      - id: cordon
        label: Cordon
        icon: ban
        when: "!let.cordoned"
        patch: {body: "{'spec': {'unschedulable': true}}", undo: {body: "{'spec': {'unschedulable': null}}"}}
        onSuccess: {toast: "${metadata.name} takes no new pods"}
      - id: uncordon
        label: Uncordon
        intent: primary
        when: let.cordoned
        patch: {body: "{'spec': {'unschedulable': null}}", undo: {body: "{'spec': {'unschedulable': true}}"}}
        onSuccess: {toast: "${metadata.name} takes new pods again"}
```

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/node/cordoned">cordoned</a></summary>

```text
detailTab "Node"
  read-only: Read-only mode is on for prod
  callout "Cordoned": warn, No new pods are scheduled here.
  field "CPU requested": 0% 0 / 3.92 cores
  field "Memory requested": 0% 0 B / 30 GiB
  field "Pods": 0% 0 / 110
  table "Capacity": Resource | Allocatable | Capacity
    row: cpu | 3.92 cores | 4 cores
    row: ephemeral-storage | 86 GiB | 100 GiB
    row: memory | 30 GiB | 32 GiB
    row: pods | 110 | 110
  table "Taints": Key | Value | Effect
  empty: No taints
  condition "MemoryPressure": True, KubeletHasInsufficientMemory, kubelet has insufficient memory available: 312Mi of 32Gi are left, below the soft eviction threshold of 500Mi since 4 minutes, 2026-12-19T09:00:00Z
  condition "DiskPressure": False, KubeletHasNoDiskPressure, kubelet has no disk pressure, 2026-12-19T09:00:00Z
  condition "KernelDeadlock": False, KernelHasNoDeadlock, kernel has no deadlock, 2026-12-19T09:00:00Z
  condition "Ready": Unknown, NodeStatusUnknown, Kubelet stopped posting node status., 2026-12-19T09:00:00Z
  chart: area, auto, 1h
    series "CPU": 0 points, loading
  events: of Node worker-1
  button "Uncordon": patch, disabled Read-only mode is on for prod
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/node/loading">loading</a></summary>

```text
detailTab "Node"
  text: loading
  table "Capacity": Resource | Allocatable | Capacity
    row: cpu | 3.92 cores | 4 cores
    row: ephemeral-storage | 86 GiB | 100 GiB
    row: memory | 30 GiB | 32 GiB
    row: pods | 110 | 110
  table "Taints": Key | Value | Effect
    row: dedicated | gpu | NoSchedule (warn)
    row: node.kubernetes.io/memory-pressure | — | NoExecute (error)
  condition "MemoryPressure": True, KubeletHasInsufficientMemory, kubelet has insufficient memory available: 312Mi of 32Gi are left, below the soft eviction threshold of 500Mi since 4 minutes, 2026-12-19T09:00:00Z
  condition "DiskPressure": False, KubeletHasNoDiskPressure, kubelet has no disk pressure, 2026-12-19T09:00:00Z
  condition "KernelDeadlock": False, KernelHasNoDeadlock, kernel has no deadlock, 2026-12-19T09:00:00Z
  condition "Ready": Unknown, NodeStatusUnknown, Kubelet stopped posting node status., 2026-12-19T09:00:00Z
  chart: area, auto, 1h
    series "CPU": 0 points, loading
  events: of Node worker-1
  button "Cordon": patch
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/node/no-permission">no-permission</a></summary>

```text
detailTab "Node"
  text: What its pods ask for is not known, as you may not list the pods of all namespaces.
  table "Capacity": Resource | Allocatable | Capacity
    row: cpu | 3.92 cores | 4 cores
    row: ephemeral-storage | 86 GiB | 100 GiB
    row: memory | 30 GiB | 32 GiB
    row: pods | 110 | 110
  table "Taints": Key | Value | Effect
    row: dedicated | gpu | NoSchedule (warn)
    row: node.kubernetes.io/memory-pressure | — | NoExecute (error)
  condition "MemoryPressure": True, KubeletHasInsufficientMemory, kubelet has insufficient memory available: 312Mi of 32Gi are left, below the soft eviction threshold of 500Mi since 4 minutes, 2026-12-19T09:00:00Z
  condition "DiskPressure": False, KubeletHasNoDiskPressure, kubelet has no disk pressure, 2026-12-19T09:00:00Z
  condition "KernelDeadlock": False, KernelHasNoDeadlock, kernel has no deadlock, 2026-12-19T09:00:00Z
  condition "Ready": Unknown, NodeStatusUnknown, Kubelet stopped posting node status., 2026-12-19T09:00:00Z
  chart: area, auto, 1h
    series "CPU": 0 points, loading
  events: of Node worker-1
  button "Cordon": patch
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/node/pressure">pressure</a></summary>

```text
detailTab "Node"
  field "CPU requested": 87% 3.4 / 3.92 cores (warn)
  field "Memory requested": 80% 24 / 30 GiB (warn)
  field "Pods": 28% 31 / 110
  table "Capacity": Resource | Allocatable | Capacity
    row: cpu | 3.92 cores | 4 cores
    row: ephemeral-storage | 86 GiB | 100 GiB
    row: memory | 30 GiB | 32 GiB
    row: pods | 110 | 110
  table "Taints": Key | Value | Effect
    row: dedicated | gpu | NoSchedule (warn)
    row: node.kubernetes.io/memory-pressure | — | NoExecute (error)
  condition "MemoryPressure": True, KubeletHasInsufficientMemory, kubelet has insufficient memory available: 312Mi of 32Gi are left, below the soft eviction threshold of 500Mi since 4 minutes, 2026-12-19T09:00:00Z
  condition "DiskPressure": False, KubeletHasNoDiskPressure, kubelet has no disk pressure, 2026-12-19T09:00:00Z
  condition "KernelDeadlock": False, KernelHasNoDeadlock, kernel has no deadlock, 2026-12-19T09:00:00Z
  condition "Ready": Unknown, NodeStatusUnknown, Kubelet stopped posting node status., 2026-12-19T09:00:00Z
  chart: area, auto, 1h
    series "CPU": 4 points
  events: of Node worker-1
  button "Cordon": patch
```

</details>

## core-ui: pod

```yaml
# Row 11 of docs/PLUGIN_UI.md, section 12: a Pod.
schema: ui/1.0
slot: detailTab
id: pod
label: Pod
gvr: core.v1.pods
let:
  statuses: "status.?containerStatuses.orValue([])"
  waiting: "let.statuses.filter(s, s.?state.?waiting.?reason.orValue('') in ['CrashLoopBackOff', 'ImagePullBackOff', 'ErrImagePull', 'CreateContainerConfigError'])"
  running: "status.?phase.orValue('') == 'Running'"
blocks:
  - when: size(let.waiting) > 0
    callout:
      tone: error
      title: "${plural(size(let.waiting), 'container')} cannot start"
      body: "${let.waiting.map(c, c.name + ': ' + c.state.waiting.?message.orValue(c.state.waiting.reason)).join('. ')}"
      actions:
        - {label: Last logs, icon: scroll, openPanel: logs, container: "let.waiting[0].name"}
  - when: size(let.waiting) > 0
    events: {types: [Warning], compact: true}
  - fields:
      items:
        - {label: Phase, value: {badge: "status.?phase.orValue('Unknown')"}}
        - {label: Node, value: {ref: "has(spec.nodeName) ? ref('core.v1.nodes', '', spec.nodeName) : {}", empty: Not scheduled yet}}
        - {label: Pod IP, value: {text: "status.?podIP.orValue('')", mono: true}}
        - {label: Service account, value: {ref: "ref('core.v1.serviceaccounts', metadata.namespace, spec.?serviceAccountName.orValue('default'))"}}
        - {label: Controlled by, value: {ref: controllerRef(metadata), showKind: true}, when: controllerRef(metadata) != null}
        - {label: Quality of service, value: "status.?qosClass.orValue('')"}
        - {label: Started, value: {time: "status.?startTime.orValue('')"}}
  - section:
      title: Containers
      blocks:
        - repeat: spec.containers
          as: c
          key: c.name
          blocks:
            - let: {state: "let.statuses.filter(s, s.name == c.name)[?0].orValue({})"}
              card:
                title: "${c.name}"
                subtitle: "${c.image}"
                icon: box
                badge:
                  badge: >-
                    let.state.?state.?waiting.?reason.or(let.state.?state.?terminated.?reason)
                    .orValue(let.state.?state.?running.hasValue() ? 'Running' : 'Pending')
                blocks:
                  - fields:
                      items:
                        - {label: Ready, value: {bool: "let.state.?ready.orValue(false)"}}
                        - {label: Restarts, value: {number: "let.state.?restartCount.orValue(0)", tone: "let.state.?restartCount.orValue(0) > 5 ? 'warn' : 'neutral'"}}
                        - {label: Tag, value: {text: parseImage(c.image).tag, mono: true}}
                        - {label: CPU, value: {quantity: "c.?resources.?requests.?cpu.orValue('')", unit: cpu, of: "c.?resources.?limits.?cpu.orValue(null)"}}
                        - {label: Memory, value: {quantity: "c.?resources.?requests.?memory.orValue('')", unit: bytes, of: "c.?resources.?limits.?memory.orValue(null)"}}
                        - label: Last exit
                          when: "let.state.?lastState.?terminated.hasValue()"
                          value: {text: "let.state.lastState.terminated.?reason.orValue('') + ' (' + string(let.state.lastState.terminated.exitCode) + ')'", tone: error}
                        - {label: Ports, value: {chips: "c.ports.map(p, string(p.containerPort) + '/' + p.?protocol.orValue('TCP'))"}, when: has(c.ports)}
                actions:
                  - {id: logs, label: Logs, icon: scroll, openPanel: logs, container: c.name}
                  - {id: shell, label: Shell, icon: terminal, openPanel: terminal, container: c.name, disabledWhen: "!let.state.?state.?running.hasValue()", disabledReason: The container does not run}
                  - {id: forward, label: Forward port, openPanel: portForward, port: "c.ports[0].containerPort", when: "has(c.ports) && 'portForward' in host.cluster.capabilities"}
  - tabs:
      - {id: conditions, label: Conditions, blocks: [{conditions: null}]}
      - {id: logs, label: Logs, blocks: [{logs: {pod: self}}]}
      - {id: terminal, label: Terminal, when: let.running, blocks: [{terminal: {pod: self}}]}
      - {id: events, label: Events, blocks: [{events: {}}]}
      - id: usage
        label: Usage
        blocks:
          - chart:
              kind: area
              unit: cpu
              series: [{label: CPU, usage: cpu}]
              markers:
                - {label: requested, value: "spec.containers.sumBy(c, cores(c.?resources.?requests.?cpu.orValue('0')))", tone: info}
                - {label: limit, value: "spec.containers.sumBy(c, cores(c.?resources.?limits.?cpu.orValue('0')))", tone: warn}
          - chart:
              unit: bytes
              series: [{label: Memory, usage: memory}]
      - {id: yaml, label: YAML, blocks: [{yaml: {}}]}
```

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/pod/crashing">crashing</a></summary>

```text
detailTab "Pod"
  callout "1 container cannot start": error, app: back-off 5m0s restarting failed container=app pod=web-7d9f6c-x2x9k
    button "Last logs": openPanel
  events: of Pod shop/web-7d9f6c-x2x9k
  field "Phase": Running (ok)
  field "Node": worker-1
  field "Pod IP": 10.0.3.7
  field "Service account": web
  field "Quality of service": —
  field "Started": —
  section "Containers"
    card "app": registry.example.com/shop/web:4.2.0, CrashLoopBackOff (error)
      button "Logs": openPanel
      button "Shell": openPanel, disabled The container does not run
      field "Ready": No
      field "Restarts": 12 (warn)
      field "Tag": 4.2.0
      field "CPU": 100m / 500m
      field "Memory": 128 / 256 MiB
      field "Last exit": Error (1) (error)
      field "Ports": [8080/TCP] [9090/UDP]
    card "metrics": registry.example.com/metrics:2, Running (ok)
      button "Logs": openPanel
      button "Shell": openPanel
      field "Ready": Yes
      field "Restarts": 0
      field "Tag": 2
      field "CPU": —
      field "Memory": 32 MiB
  tab "Conditions": open
    condition "Ready": False, ContainersNotReady, containers with unready status: [app], 2026-12-20T11:50:00Z
  tab "Logs"
  tab "Terminal"
  tab "Events"
  tab "Usage"
  tab "YAML"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/pod/running">running</a></summary>

```text
detailTab "Pod"
  field "Phase": Running (ok)
  field "Node": worker-1
  field "Pod IP": 10.0.3.7
  field "Service account": web
  field "Controlled by": ReplicaSet web-7d9f6c
  field "Quality of service": —
  field "Started": —
  section "Containers"
    card "app": registry.example.com/shop/web:4.2.0, Running (ok)
      button "Logs": openPanel
      button "Shell": openPanel
      button "Forward port": openPanel
      field "Ready": Yes
      field "Restarts": 2
      field "Tag": 4.2.0
      field "CPU": 100m / 500m
      field "Memory": 128 / 256 MiB
      field "Last exit": OOMKilled (137) (error)
      field "Ports": [8080/TCP] [9090/UDP]
    card "metrics": registry.example.com/metrics:2, Running (ok)
      button "Logs": openPanel
      button "Shell": openPanel
      field "Ready": Yes
      field "Restarts": 0
      field "Tag": 2
      field "CPU": —
      field "Memory": 32 MiB
  tab "Conditions": open
    condition "Ready": True, 2026-12-19T12:00:40Z
    condition "PodScheduled": True, 2026-12-19T12:00:00Z
  tab "Logs"
  tab "Terminal"
  tab "Events"
  tab "Usage"
  tab "YAML"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/pod/unscheduled">unscheduled</a></summary>

```text
detailTab "Pod"
  field "Phase": Pending (info)
  field "Node": Not scheduled yet
  field "Pod IP": —
  field "Service account": web
  field "Controlled by": ReplicaSet web-7d9f6c
  field "Quality of service": —
  field "Started": —
  section "Containers"
    card "app": registry.example.com/shop/web:4.2.0, Pending (info)
      button "Logs": openPanel
      button "Shell": openPanel, disabled The container does not run
      field "Ready": No
      field "Restarts": 0
      field "Tag": 4.2.0
      field "CPU": 100m / 500m
      field "Memory": 128 / 256 MiB
      field "Ports": [8080/TCP] [9090/UDP]
    card "metrics": registry.example.com/metrics:2, Pending (info)
      button "Logs": openPanel
      button "Shell": openPanel, disabled The container does not run
      field "Ready": No
      field "Restarts": 0
      field "Tag": 2
      field "CPU": —
      field "Memory": 32 MiB
  tab "Conditions": open
    condition "PodScheduled": False, Unschedulable, 0/3 nodes are available: 3 Insufficient cpu.
  tab "Logs"
  tab "Events"
  tab "Usage"
  tab "YAML"
```

</details>

## core-ui: pvc

```yaml
# Row 16 of docs/PLUGIN_UI.md, section 12: a PersistentVolumeClaim, with a dialog
# to make it larger where its storage class lets it grow.
schema: ui/1.0
slot: detailTab
id: pvc
label: Volume
gvr: core.v1.persistentvolumeclaims
data:
  class:
    lookup: {gvr: storage.k8s.io.v1.storageclasses, name: "spec.?storageClassName.orValue('')"}
let:
  requested: spec.resources.requests.storage
  size: status.?capacity.?storage.orValue('')
  grows: "sources.class.state == 'ready' && data.class != null && data.class.?allowVolumeExpansion.orValue(false)"
  resizing: "let.size != '' && quantity(let.size).compareTo(quantity(let.requested)) < 0"
blocks:
  - when: "status.?phase.orValue('') == 'Pending'"
    callout: {tone: warn, title: Waits for a volume, body: "Nothing has bound this claim yet. Its events say what is missing."}
  - when: let.resizing
    callout: {tone: info, title: "Growing to ${formatQuantity(let.requested, 'bytes')}", body: "${status.?conditions.orValue([]).map(c, c.?message.orValue(c.type)).join(' ')}"}
  - fields:
      items:
        - {label: Phase, value: {badge: "status.?phase.orValue('Unknown')"}}
        - {label: Size, value: {quantity: let.size, unit: bytes, empty: Not bound}}
        - {label: Requested, value: {quantity: let.requested, unit: bytes}}
        - {label: Storage class, value: {ref: "has(spec.storageClassName) ? ref('storage.k8s.io.v1.storageclasses', '', spec.storageClassName) : {}"}}
        - {label: Access modes, value: {chips: spec.accessModes}}
        - {label: Volume, value: {ref: "has(spec.volumeName) ? ref('core.v1.persistentvolumes', '', spec.volumeName) : {}", empty: Not bound}}
        - {label: Volume mode, value: "spec.?volumeMode.orValue('Filesystem')"}
  - actions:
      - id: expand
        label: Expand
        icon: gauge
        dialog: expand
        disabledWhen: "!let.grows || let.size == ''"
        disabledReason: >-
          ${let.size == '' ? 'The claim has no volume yet' : sources.class.state != 'ready' ? 'Its storage class is not known'
          : 'Its storage class does not allow volumes to grow'}
dialogs:
  expand:
    title: "Expand ${metadata.name}"
    form:
      inputs:
        - id: size
          label: New size
          type: quantity
          unit: bytes
          required: true
          default: let.requested
          help: A volume cannot be made smaller again.
          validate:
            - {rule: "quantity(input.size).compareTo(quantity(let.requested)) > 0", message: "Give more than the ${let.requested} that it asks for now."}
    submit:
      label: Expand
      patch: {body: "{'spec': {'resources': {'requests': {'storage': input.size}}}}"}
```

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/pvc/bound">bound</a></summary>

```text
detailTab "Volume"
  field "Phase": Bound (ok)
  field "Size": 20 GiB
  field "Requested": 20 GiB
  field "Storage class": fast
  field "Access modes": [ReadWriteOnce]
  field "Volume": pvc-9c000000-0000-4000-8000-000000000001
  field "Volume mode": Filesystem
  button "Expand": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/pvc/expand">expand</a></summary>

```text
detailTab "Volume"
  dialog "Expand data-postgres-0"
    input "New size": quantity, 10Gi, required, Give more than the 20Gi that it asks for now., A volume cannot be made smaller again.
    button "Expand": patch
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/pvc/growing">growing</a></summary>

```text
detailTab "Volume"
  callout "Growing to 40 GiB": info, Waiting for user to (re-)start a pod to finish file system resize of volume on node.
  field "Phase": Bound (ok)
  field "Size": 20 GiB
  field "Requested": 40 GiB
  field "Storage class": fast
  field "Access modes": [ReadWriteOnce]
  field "Volume": pvc-9c000000-0000-4000-8000-000000000001
  field "Volume mode": Filesystem
  button "Expand": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/pvc/no-permission">no-permission</a></summary>

```text
detailTab "Volume"
  field "Phase": Bound (ok)
  field "Size": 20 GiB
  field "Requested": 20 GiB
  field "Storage class": fast
  field "Access modes": [ReadWriteOnce]
  field "Volume": pvc-9c000000-0000-4000-8000-000000000001
  field "Volume mode": Filesystem
  button "Expand": dialog, disabled Its storage class is not known
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/core-ui/pvc/pending">pending</a></summary>

```text
detailTab "Volume"
  callout "Waits for a volume": warn, Nothing has bound this claim yet. Its events say what is missing.
  field "Phase": Pending (info)
  field "Size": Not bound
  field "Requested": 20 GiB
  field "Storage class": slow
  field "Access modes": [ReadWriteOnce]
  field "Volume": Not bound
  field "Volume mode": Filesystem
  button "Expand": dialog, disabled The claim has no volume yet
```

</details>

## crossplane-ui: trace

```yaml
# Row 36 of docs/PLUGIN_UI.md, section 12: a Crossplane composite resource, with
# the tree that "crossplane beta trace" prints.
schema: ui/1.1
slot: detailTab
id: trace
label: Composition
gvr: platform.example.org.v1alpha1.xdatabases
blocks:
  - conditions: null
    polarity: {Synced: positive}
  - section:
      title: Composed resources
      blocks:
        - tree:
            source: {references: {root: self, follow: "item.?spec.resourceRefs.orValue([]).filter(r, has(r.name)).map(r, refOf(r))"}}
            expandDepth: 3
            node:
              label: "${item.kind}/${item.metadata.name}"
              value: {badge: "conditionStatus(item, 'Ready') == 'True' ? 'Ready' : condition(item, 'Ready').?reason.orValue('Waiting')", tone: "conditionStatus(item, 'Ready') == 'True' ? 'ok' : 'warn'"}
              accessories:
                - {badge: "conditionStatus(item, 'Synced') == 'False' ? 'Not synced' : ''", tone: error}
                - {text: "conditionStatus(item, 'Ready') == 'True' ? '' : condition(item, 'Ready').?message.orValue('')", maxLines: 0}
  - table:
      title: Resource references
      rows: "spec.?resourceRefs.orValue([])"
      columns:
        - {label: Kind, value: {text: row.kind}}
        - {label: Name, value: {ref: refOf(row)}}
      empty: Nothing composed yet
  - actions:
      - id: pause
        label: Pause
        when: "metadata.?annotations['crossplane.io/paused'].orValue('') != 'true'"
        patch: {body: "{'metadata': {'annotations': {'crossplane.io/paused': 'true'}}}", undo: {body: "{'metadata': {'annotations': {'crossplane.io/paused': null}}}"}}
      - id: resume
        label: Resume
        when: "metadata.?annotations['crossplane.io/paused'].orValue('') == 'true'"
        patch: {body: "{'metadata': {'annotations': {'crossplane.io/paused': null}}}"}
```

<details><summary><a href="../../testdata/ui-conformance/models/crossplane-ui/trace/creating">creating</a></summary>

```text
detailTab "Composition"
  condition "Synced": True, ReconcileSuccess, 2026-12-20T11:30:00Z
  condition "Ready": False, Creating, Unready resources: db, 2026-12-20T11:30:00Z
  section "Composed resources"
    node "XDatabase/orders-7k2pq": Creating (warn), Unready resources: db
      node "XNetwork/orders-7k2pq-net": Ready (ok)
        node "VPC/orders-7k2pq-vpc": Ready (ok)
      node "Instance/orders-7k2pq-db": Creating (warn)
      node "Object orders-7k2pq-secret": kubernetes.crossplane.io.v1alpha2.objects is not declared by the plugin (a lookup needs get), warn
      node "ParameterGroup orders-7k2pq-params": Does not exist, warn
  table "Resource references": Kind | Name
    row: XNetwork | XNetwork/orders-7k2pq-net
    row: Instance | Instance/orders-7k2pq-db
    row: Object | Object/orders-7k2pq-secret
    row: ParameterGroup | ParameterGroup/orders-7k2pq-params
    row: Role | (error: ui/trace.yaml:28:38: refOf: a reference needs a kind and a name)
  button "Pause": patch
```

</details>

## external-secrets-ui: externalsecret

```yaml
# Row 38 of docs/PLUGIN_UI.md, section 12: an ExternalSecret.
schema: ui/1.0
slot: detailTab
id: externalsecret
label: Sync
gvr: external-secrets.io.v1.externalsecrets
let:
  target: "spec.?target.?name.orValue(metadata.name)"
  interval: "spec.?refreshInterval.orValue('1h')"
blocks:
  - when: "conditionStatus(self, 'Ready') == 'False'"
    callout:
      tone: error
      title: "The Secret ${let.target} is not up to date"
      body: "${condition(self, 'Ready').?message.orValue('')}"
  - fields:
      items:
        - {label: State, value: {badge: "condition(self, 'Ready').?reason.orValue('Unknown')", tone: readiness(self).tone}}
        - {label: Last sync, value: {time: "status.?refreshTime.orValue('')", empty: never}}
        - label: Next sync
          when: "has(status.refreshTime) && seconds(let.interval) > 0.0"
          value: {time: "t(status.refreshTime) + duration(let.interval)"}
        - {label: Every, value: {duration: let.interval}, when: seconds(let.interval) > 0.0}
        - {label: Every, value: "'Never again: its interval is 0'", when: seconds(let.interval) == 0.0}
        - {label: Secret, value: {ref: "ref('core.v1.secrets', metadata.namespace, let.target)"}}
        - {label: Store, value: {ref: "{'group': 'external-secrets.io', 'kind': spec.secretStoreRef.?kind.orValue('SecretStore'), 'namespace': metadata.namespace, 'name': spec.secretStoreRef.name}", showKind: true}, when: has(spec.secretStoreRef)}
        - {label: When this is deleted, value: "spec.?target.?creationPolicy.orValue('Owner') == 'Owner' ? 'The Secret goes, too' : 'The Secret stays'"}
  - table:
      title: Keys
      rows: "spec.?data.orValue([])"
      empty: "Every key of the store that dataFrom finds"
      columns:
        - {label: Key, value: {text: row.secretKey, mono: true, maxLines: 0}}
        - {label: From, value: {text: "row.remoteRef.key + (has(row.remoteRef.property) ? ' · ' + row.remoteRef.property : '')", mono: true, maxLines: 0}}
        - {label: Version, value: {text: "row.remoteRef.?version.orValue('')", empty: latest}}
  - conditions: null
  - actions:
      - id: sync
        label: Sync now
        icon: refresh-cw
        intent: primary
        patch: {body: "{'metadata': {'annotations': {'force-sync': string(host.now)}}}"}
        onSuccess: {toast: "Asked for ${let.target} to be synced"}
```

<details><summary><a href="../../testdata/ui-conformance/models/external-secrets-ui/externalsecret/failed">failed</a></summary>

```text
detailTab "Sync"
  read-only: Read-only mode is on for prod
  callout "The Secret database-credentials is not up to date": error, could not get secret data from provider
  field "State": SecretSyncedError (error)
  field "Last sync": 2026-12-20T11:20:00Z
  field "Next sync": 2026-12-20T12:20:00Z
  field "Every": 1h
  field "Secret": database-credentials
  field "Store": ClusterSecretStore vault
  field "When this is deleted": The Secret goes, too
  table "Keys": Key | From | Version
    row: username | shop/database · username | latest
    row: password | shop/database · password | 3
  condition "Ready": False, SecretSyncedError, could not get secret data from provider, 2026-12-20T11:20:00Z
  button "Sync now": patch, disabled Read-only mode is on for prod
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/external-secrets-ui/externalsecret/new">new</a></summary>

```text
detailTab "Sync"
  field "State": Unknown
  field "Last sync": never
  field "Every": Never again: its interval is 0
  field "Secret": database
  field "Store": ClusterSecretStore vault
  field "When this is deleted": The Secret goes, too
  table "Keys": Key | From | Version
  empty: Every key of the store that dataFrom finds
  button "Sync now": patch
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/external-secrets-ui/externalsecret/synced">synced</a></summary>

```text
detailTab "Sync"
  field "State": SecretSynced (ok)
  field "Last sync": 2026-12-20T11:20:00Z
  field "Next sync": 2026-12-20T12:20:00Z
  field "Every": 1h
  field "Secret": database-credentials
  field "Store": ClusterSecretStore vault
  field "When this is deleted": The Secret goes, too
  table "Keys": Key | From | Version
    row: username | shop/database · username | latest
    row: password | shop/database · password | 3
  condition "Ready": True, SecretSynced, secret synced, 2026-11-01T00:00:10Z
  button "Sync now": patch
```

</details>

## flux-ui: attention

```yaml
# Objects of several kinds in one list, with an action for some of the kinds.
schema: ui/1.1
slot: page
id: attention
label: Needs attention
data:
  wrong:
    lookupAll:
      kinds: [kustomize.toolkit.fluxcd.io.v1.kustomizations, helm.toolkit.fluxcd.io.v2.helmreleases, source.toolkit.fluxcd.io.v1.buckets]
      filter: "readiness(item).state in ['Failed', 'Suspended']"
blocks:
  - table:
      title: "Failing or suspended (${total})"
      rows: data.wrong
      rowKey: row.metadata.uid
      select: multi
      columns:
        - {label: Kind, value: row.kind}
        - {label: Name, value: {ref: row}}
        - {label: State, value: {badge: readiness(row).state, tone: readiness(row).tone}}
        - {label: Message, value: {text: readiness(row).message, maxLines: 0}}
      empty: Nothing failed
      rowActions:
        - label: Resume
          target: row
          kinds: [kustomize.toolkit.fluxcd.io.v1.kustomizations, helm.toolkit.fluxcd.io.v2.helmreleases]
          disabledWhen: "!row.?spec.?suspend.orValue(false)"
          disabledReason: It is not suspended
          patch: {body: "{'spec': {'suspend': false}}"}
      bulkActions:
        - label: Resume
          target: row
          kinds: [kustomize.toolkit.fluxcd.io.v1.kustomizations, helm.toolkit.fluxcd.io.v2.helmreleases]
          when: row.?spec.?suspend.orValue(false)
          patch: {body: "{'spec': {'suspend': false}}"}
          confirm: "Resume ${total}?"
```

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/attention/none">none</a></summary>

```text
page "Needs attention"
  table "Failing or suspended (0)": Kind | Name | State | Message
    button "Resume": patch, asks Resume
  empty: Nothing failed
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/attention/several-kinds">several-kinds</a></summary>

```text
page "Needs attention"
  table "Failing or suspended (3)": Kind | Name | State | Message
    row: Kustomization | infrastructure | Failed (error) | kustomize build failed: no such file
      button "Resume": patch, disabled It is not suspended
    row: HelmRelease | podinfo | Suspended (warn) | —
      button "Resume": patch
    row: Bucket | charts | Failed (error) | access denied
      button "Resume": patch, disabled Bucket is not one of the kinds that this is for
    button "Resume": patch, asks Resume
```

</details>

## flux-ui: helmrelease

```yaml
# Row 26 of docs/PLUGIN_UI.md, section 12: a Flux HelmRelease.
schema: ui/1.0
slot: detailTab
id: helmrelease
label: Flux
gvr: helm.toolkit.fluxcd.io.v2.helmreleases
let:
  state: readiness(self)
  history: "status.?history.orValue([])"
  chart: "spec.?chart.?spec.orValue({})"
  source: "has(spec.chartRef) ? spec.chartRef : let.chart.sourceRef"
blocks:
  - fields:
      layout: inline
      items:
        - {label: State, value: {badge: let.state.state, tone: let.state.tone}}
        - {label: Chart, value: "has(spec.chartRef) ? spec.chartRef.name : let.chart.?chart.orValue('')"}
        - {label: Version, value: {text: "let.history[?0].?chartVersion.or(let.chart.?version).orValue('*')", mono: true}}
        - {label: Interval, value: {duration: spec.interval}}
  - when: "let.state.state == 'Failed'"
    callout:
      tone: error
      title: "${let.state.reason}"
      body: "${let.state.message}"
      actions: [{label: Events, navigate: {to: tab, tab: events}}]
  - fields:
      items:
        - {label: Source, value: {ref: "{'group': 'source.toolkit.fluxcd.io', 'kind': let.source.kind, 'namespace': let.source.?namespace.orValue(metadata.namespace), 'name': let.source.name}", showKind: true}}
        - {label: Release, value: "spec.?targetNamespace.orValue(metadata.namespace) + '/' + spec.?releaseName.orValue(metadata.name)"}
        - {label: Last attempt, value: {text: "status.?lastAttemptedRevision.orValue('')", mono: true}}
        - {label: Failures, value: {number: "status.?failures.orValue(0)", tone: "status.?failures.orValue(0) > 0 ? 'error' : 'neutral'"}}
        - {label: Install failures, value: {number: status.installFailures, tone: error}, when: "status.?installFailures.orValue(0) > 0"}
        - {label: Upgrade failures, value: {number: status.upgradeFailures, tone: error}, when: "status.?upgradeFailures.orValue(0) > 0"}
  - actions:
      - id: reconcile
        label: Reconcile
        icon: refresh-cw
        intent: primary
        disabledWhen: "spec.?suspend.orValue(false)"
        disabledReason: It is suspended
        patch: {body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now)}}}"}
      - id: suspend
        label: Suspend
        when: "!spec.?suspend.orValue(false)"
        patch: {body: "{'spec': {'suspend': true}}", undo: {body: "{'spec': {'suspend': null}}"}}
      - id: resume
        label: Resume
        when: "spec.?suspend.orValue(false)"
        patch: {body: "{'spec': {'suspend': null}}"}
      - id: force
        label: Force an upgrade
        when: "!spec.?suspend.orValue(false)"
        patch: {body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now), 'reconcile.fluxcd.io/forceAt': string(host.now)}}}"}
        confirm: {title: "Upgrade ${metadata.name} even if nothing changed?", preview: true}
      - id: reset
        label: Reset failures
        when: "status.?failures.orValue(0) > 0 && !spec.?suspend.orValue(false)"
        patch: {body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now), 'reconcile.fluxcd.io/resetAt': string(host.now)}}}"}
  - section:
      title: History
      blocks:
        - when: size(let.history) == 0
          text: Nothing was released yet
        - when: size(let.history) > 0
          timeline:
            items: let.history
            item:
              time: item.lastDeployed
              title: "Revision ${item.version}: ${item.chartName} ${item.chartVersion}"
              body: "${item.status}${has(item.appVersion) ? ', app ' + item.appVersion : ''}"
              tone: "{'deployed': 'ok', 'failed': 'error'}[?item.status].orValue('neutral')"
  - when: has(status.inventory)
    table:
      title: "Inventory (${total})"
      rows: status.inventory.entries
      paged: true
      rowKey: row.id
      # <namespace>_<name>_<group>_<kind>
      let: {id: "row.id.split('_')"}
      columns:
        - {label: Kind, value: "let.id[3]"}
        - {label: Name, value: {ref: "{'group': let.id[2], 'kind': let.id[3], 'namespace': let.id[0], 'name': let.id[1], 'text': let.id[1]}"}}
        - {label: Namespace, value: "let.id[0]"}
  - conditions: null
```

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/helmrelease/failed">failed</a></summary>

```text
detailTab "Flux"
  field "State": Failed (error)
  field "Chart": web
  field "Version": 1.6.0
  field "Interval": 10m
  callout "UpgradeFailed": error, Helm upgrade failed for release shop/web with chart web@1.6.0: cannot patch "web" with kind Deployment: Deployment.apps "web" is invalid: spec.selector: Invalid value: field is immutable
    button "Events": navigate
  field "Source": HelmRepository example
  field "Release": shop/web
  field "Last attempt": 1.6.0
  field "Failures": 4 (error)
  field "Upgrade failures": 3 (error)
  button "Reconcile": patch
  button "Suspend": patch
  button "Force an upgrade": patch, asks Upgrade web even if nothing changed?
  button "Reset failures": patch
  section "History"
    entry "Revision 4: web 1.6.0": 2026-12-20T11:30:00Z, failed, app 4.3, error
    entry "Revision 3: web 1.5.1": 2026-12-19T08:15:00Z, deployed, app 4.2, ok
  table "Inventory (3)": Kind | Name | Namespace
    row: Service | web | shop
    row: Deployment | web | shop
    row: ClusterRole | web-reader | —
  condition "Ready": False, UpgradeFailed, Helm upgrade failed for release shop/web with chart web@1.6.0: cannot patch "web" with kind Deployment: Deployment.apps "web" is invalid: spec.selector: Invalid value: field is immutable, 2026-12-20T11:30:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/helmrelease/ready">ready</a></summary>

```text
detailTab "Flux"
  field "State": Ready (ok)
  field "Chart": web
  field "Version": 1.5.1
  field "Interval": 10m
  field "Source": HelmRepository example
  field "Release": shop/web
  field "Last attempt": 1.5.1
  field "Failures": 0
  button "Reconcile": patch
  button "Suspend": patch
  button "Force an upgrade": patch, asks Upgrade web even if nothing changed?
  section "History"
    entry "Revision 3: web 1.5.1": 2026-12-19T08:15:00Z, deployed, app 4.2, ok
    entry "Revision 2: web 1.5.0": 2026-12-12T14:30:00Z, superseded, app 4.1
  table "Inventory (3)": Kind | Name | Namespace
    row: Service | web | shop
    row: Deployment | web | shop
    row: ClusterRole | web-reader | —
  condition "Ready": True, UpgradeSucceeded, Helm upgrade succeeded for release shop/web.v3 with chart web@1.5.1, 2026-12-19T08:15:00Z
  condition "Released": True, UpgradeSucceeded, Helm upgrade succeeded for release shop/web.v3 with chart web@1.5.1, 2026-12-19T08:15:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/helmrelease/suspended-new">suspended-new</a></summary>

```text
detailTab "Flux"
  field "State": Suspended (warn)
  field "Chart": web
  field "Version": 1.5.x
  field "Interval": 10m
  field "Source": HelmRepository example
  field "Release": shop/web
  field "Last attempt": —
  field "Failures": 0
  button "Reconcile": patch, disabled It is suspended
  button "Resume": patch
  section "History"
    text: Nothing was released yet
```

</details>

## flux-ui: kustomization-status

```yaml
# The experiment's Flux Kustomization tab (spikes/pluginui/plugins/flux-ui/
# ui/kustomization.yaml), ported to ui/1.0: readiness() replaces the
# condition expressions, conditions is the host block, the inventory is a
# paged rows table with a per-row let, and reconcile, suspend and resume are
# declarative patches instead of Wasm commands.
schema: ui/1.0
slot: detailTab
id: kustomization-status
label: Flux
gvr: kustomize.toolkit.fluxcd.io.v1.kustomizations
blocks:
  - fields:
      layout: inline
      items:
        - label: Ready
          value: {badge: "readiness(self).state", tone: "readiness(self).tone"}
        - label: Suspended
          when: "spec.?suspend.orValue(false)"
          value: {badge: "'Suspended'", tone: warn}
        - label: Revision
          value: {text: "status.?lastAppliedRevision.orValue('')", mono: true}
        - label: Source
          value: {ref: "refOf(spec.sourceRef, metadata.namespace)", showKind: true}
        - label: Interval
          value: {duration: spec.interval}
  - when: "readiness(self).state == 'Failed'"
    callout: {title: "Reconciliation failed", body: "${readiness(self).message}", tone: error}
  - fields:
      items:
        - label: Path
          value: {text: "spec.?path.orValue('./')", mono: true}
        - label: Prune
          value: {bool: "spec.?prune.orValue(false)"}
        - label: Target namespace
          when: "has(spec.targetNamespace)"
          value: {text: spec.targetNamespace}
        - label: Depends on
          when: "size(spec.?dependsOn.orValue([])) > 0"
          value:
            chips: spec.dependsOn
            item: {text: "item.?namespace.orValue(metadata.namespace) + '/' + item.name"}
        - label: Last reconciled
          value: {time: "condition(self, 'Ready').?lastTransitionTime.orValue('')"}
  - conditions: "status.?conditions.orValue([])"
  - table:
      title: "Inventory (${plural(total, 'object')})"
      rows: "status.?inventory.entries.orValue([])"
      paged: true
      let: {p: "row.id.split('_')"}
      columns:
        - {label: Kind, value: {text: "let.p[3]"}}
        - {label: Name, value: {ref: "{'group': let.p[2], 'kind': let.p[3], 'namespace': let.p[0], 'name': let.p[1]}"}}
        - {label: Namespace, value: {text: "let.p[0]", tone: neutral}}
        - {label: API version, value: {text: "let.p[2] == '' ? row.v : let.p[2] + '/' + row.v", tone: neutral}}
      empty: Nothing applied yet
  - actions:
      - id: reconcile
        label: Reconcile now
        intent: primary
        when: "!spec.?suspend.orValue(false)"
        patch: {body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now)}}}"}
        onSuccess: {toast: "Reconcile requested for ${metadata.name}"}
      - id: suspend
        label: Suspend
        when: "!spec.?suspend.orValue(false)"
        patch: {body: "{'spec': {'suspend': true}}", undo: {body: "{'spec': {'suspend': false}}"}}
        confirm:
          title: "Suspend ${metadata.name}?"
          body: "Flux stops applying changes from ${spec.sourceRef.kind}/${spec.sourceRef.name} until it is resumed."
          preview: true
      - id: resume
        label: Resume
        when: "spec.?suspend.orValue(false)"
        patch: {body: "{'spec': {'suspend': false}}"}
      - id: open-source
        label: Open source
        open: "refOf(spec.sourceRef, metadata.namespace)"
```

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/kustomization-status/empty-lists">empty-lists</a></summary>

```text
detailTab "Flux"
  field "Ready": Unknown
  field "Revision": main@sha1:4f2c9e1a7b3d5c8e0f1a2b3c4d5e6f708192a3b4
  field "Source": GitRepository/flux-system
  field "Interval": 10m
  field "Path": ./clusters/prod/apps
  field "Prune": Yes
  field "Target namespace": shop
  field "Last reconciled": —
  table "Inventory (0 objects)": Kind | Name | Namespace | API version
  empty: Nothing applied yet
  button "Reconcile now": patch
  button "Suspend": patch, asks Suspend apps?
  button "Open source": open
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/kustomization-status/failed">failed</a></summary>

```text
detailTab "Flux"
  field "Ready": Failed (error)
  field "Revision": main@sha1:4f2c9e1a7b3d5c8e0f1a2b3c4d5e6f708192a3b4
  field "Source": GitRepository/flux-system
  field "Interval": 10m
  callout "Reconciliation failed": error, kustomize build failed: accumulating resources: missing file ./apps/web
  field "Path": ./clusters/prod/apps
  field "Prune": Yes
  field "Target namespace": shop
  field "Depends on": [flux-system/infrastructure] [cert-manager/cert-manager]
  field "Last reconciled": 2026-12-20T11:58:00Z
  condition "Ready": False, BuildFailed, kustomize build failed: accumulating resources: missing file ./apps/web, 2026-12-20T11:58:00Z
  table "Inventory (4 objects)": Kind | Name | Namespace | API version
    row: Deployment | checkout | shop | apps/v1
    row: Service | checkout | shop | v1
    row: Namespace | shop | — | v1
    row: Ingress | checkout | shop | networking.k8s.io/v1
  button "Reconcile now": patch
  button "Suspend": patch, asks Suspend apps?
  button "Open source": open
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/kustomization-status/failing-expression">failing-expression</a></summary>

```text
detailTab "Flux"
  field "Ready": Ready (ok)
  field "Revision": main@sha1:4f2c9e1a7b3d5c8e0f1a2b3c4d5e6f708192a3b4
  field "Source": GitRepository/flux-system
  field "Interval": 10m
  field "Path": ./clusters/prod/apps
  field "Prune": Yes
  field "Target namespace": shop
  field "Depends on": [flux-system/infrastructure] [cert-manager/cert-manager]
  field "Last reconciled": 2026-12-15T11:52:10Z
  condition "Ready": True, ReconciliationSucceeded, Applied revision: main@sha1:4f2c9e1a7b3d5c8e0f1a2b3c4d5e6f708192a3b4, 2026-12-15T11:52:10Z
  condition "Healthy": True, Succeeded, Health check passed in 4.2s, 2026-12-15T11:52:14Z
  table "Inventory (2 objects)": Kind | Name | Namespace | API version
    row: Deployment | checkout | shop | apps/v1
    row: (error: ui/kustomization.yaml:51:40: index out of bounds: 3) | (error: ui/kustomization.yaml:52:39: index out of bounds: 2) | broken | (error: ui/kustomization.yaml:54:47: index out of bounds: 2)
  button "Reconcile now": patch
  button "Suspend": patch, asks Suspend apps?
  button "Open source": open
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/kustomization-status/ready">ready</a></summary>

```text
detailTab "Flux"
  field "Ready": Ready (ok)
  field "Revision": main@sha1:4f2c9e1a7b3d5c8e0f1a2b3c4d5e6f708192a3b4
  field "Source": GitRepository/flux-system
  field "Interval": 10m
  field "Path": ./clusters/prod/apps
  field "Prune": Yes
  field "Target namespace": shop
  field "Depends on": [flux-system/infrastructure] [cert-manager/cert-manager]
  field "Last reconciled": 2026-12-15T11:52:10Z
  condition "Ready": True, ReconciliationSucceeded, Applied revision: main@sha1:4f2c9e1a7b3d5c8e0f1a2b3c4d5e6f708192a3b4, 2026-12-15T11:52:10Z
  condition "Healthy": True, Succeeded, Health check passed in 4.2s, 2026-12-15T11:52:14Z
  table "Inventory (4 objects)": Kind | Name | Namespace | API version
    row: Deployment | checkout | shop | apps/v1
    row: Service | checkout | shop | v1
    row: Namespace | shop | — | v1
    row: Ingress | checkout | shop | networking.k8s.io/v1
  button "Reconcile now": patch
  button "Suspend": patch, asks Suspend apps?
  button "Open source": open
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/kustomization-status/searched">searched</a></summary>

```text
detailTab "Flux"
  field "Ready": Ready (ok)
  field "Revision": main@sha1:4f2c9e1a7b3d5c8e0f1a2b3c4d5e6f708192a3b4
  field "Source": GitRepository/flux-system
  field "Interval": 10m
  field "Path": ./clusters/prod/apps
  field "Prune": Yes
  field "Target namespace": shop
  field "Depends on": [flux-system/infrastructure] [cert-manager/cert-manager]
  field "Last reconciled": 2026-12-15T11:52:10Z
  condition "Ready": True, ReconciliationSucceeded, Applied revision: main@sha1:4f2c9e1a7b3d5c8e0f1a2b3c4d5e6f708192a3b4, 2026-12-15T11:52:10Z
  condition "Healthy": True, Succeeded, Health check passed in 4.2s, 2026-12-15T11:52:14Z
  table "Inventory (4 objects)": Kind | Name | Namespace | API version
    row: Deployment | checkout | shop | apps/v1
  button "Reconcile now": patch
  button "Suspend": patch, asks Suspend apps?
  button "Open source": open
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/kustomization-status/second-window">second-window</a></summary>

```text
detailTab "Flux"
  field "Ready": Ready (ok)
  field "Revision": main@sha1:4f2c9e1a7b3d5c8e0f1a2b3c4d5e6f708192a3b4
  field "Source": GitRepository/flux-system
  field "Interval": 10m
  field "Path": ./clusters/prod/apps
  field "Prune": Yes
  field "Target namespace": shop
  field "Depends on": [flux-system/infrastructure] [cert-manager/cert-manager]
  field "Last reconciled": 2026-12-15T11:52:10Z
  condition "Ready": True, ReconciliationSucceeded, Applied revision: main@sha1:4f2c9e1a7b3d5c8e0f1a2b3c4d5e6f708192a3b4, 2026-12-15T11:52:10Z
  condition "Healthy": True, Succeeded, Health check passed in 4.2s, 2026-12-15T11:52:14Z
  table "Inventory (4 objects)": Kind | Name | Namespace | API version
    page: rows 3 to 4 of 4
    row: Namespace | shop | — | v1
    row: Ingress | checkout | shop | networking.k8s.io/v1
  button "Reconcile now": patch
  button "Suspend": patch, asks Suspend apps?
  button "Open source": open
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/kustomization-status/suspended">suspended</a></summary>

```text
detailTab "Flux"
  field "Ready": Suspended (warn)
  field "Suspended": Suspended (warn)
  field "Revision": main@sha1:4f2c9e1a7b3d5c8e0f1a2b3c4d5e6f708192a3b4
  field "Source": GitRepository/flux-system
  field "Interval": 10m
  field "Path": ./clusters/prod/apps
  field "Prune": Yes
  field "Target namespace": shop
  field "Depends on": [flux-system/infrastructure] [cert-manager/cert-manager]
  field "Last reconciled": 2026-12-15T11:52:10Z
  condition "Ready": True, ReconciliationSucceeded, Applied revision: main@sha1:4f2c9e1a7b3d5c8e0f1a2b3c4d5e6f708192a3b4, 2026-12-15T11:52:10Z
  condition "Healthy": True, Succeeded, Health check passed in 4.2s, 2026-12-15T11:52:14Z
  table "Inventory (4 objects)": Kind | Name | Namespace | API version
    row: Deployment | checkout | shop | apps/v1
    row: Service | checkout | shop | v1
    row: Namespace | shop | — | v1
    row: Ingress | checkout | shop | networking.k8s.io/v1
  button "Resume": patch
  button "Open source": open
```

</details>

## flux-ui: source-of

```yaml
# One field for two kinds, of an object whose kind only the reference tells.
schema: ui/1.1
slot: detailTab
id: source-of
label: Source
kinds: [kustomize.toolkit.fluxcd.io.v1.kustomizations, helm.toolkit.fluxcd.io.v2.helmreleases]
let:
  ref: "spec.?sourceRef.or(spec.?chart.spec.sourceRef).orValue({})"
data:
  source:
    lookup:
      ref: "refOf(spec.?sourceRef.or(spec.?chart.spec.sourceRef).value(), metadata.namespace)"
      kinds: [source.toolkit.fluxcd.io.v1.gitrepositories, source.toolkit.fluxcd.io.v1.buckets]
blocks:
  - fields:
      items:
        - {label: Source, value: {ref: "refOf(let.ref, metadata.namespace, 'source.toolkit.fluxcd.io')", showKind: true}}
        - {label: State, value: {badge: "readiness(data.source).state", tone: "readiness(data.source).tone"}}
  - actions:
      - label: Reconcile the source
        target: refOf(let.ref, metadata.namespace)
        kinds: [source.toolkit.fluxcd.io.v1.gitrepositories]
        patch: {body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now)}}}"}
```

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/source-of/git">git</a></summary>

```text
detailTab "Source"
  field "Source": GitRepository/flux-system
  field "State": Ready (ok)
  button "Reconcile the source": patch
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/source-of/other-kind">other-kind</a></summary>

```text
detailTab "Source"
  field "Source": Bucket/charts
  field "State": Failed (error)
  button "Reconcile the source": patch, disabled Bucket is not one of the kinds that this is for
```

</details>

## flux-ui: together

```yaml
# Two changes with one click, how the objects of references are, and a tree that
# begins below the object of the page.
schema: ui/1.1
slot: detailTab
id: together
label: Together
gvr: kustomize.toolkit.fluxcd.io.v1.kustomizations
blocks:
  - actions:
      - label: Reconcile with source
        target: refOf(spec.sourceRef, metadata.namespace)
        kinds: [source.toolkit.fluxcd.io.v1.gitrepositories]
        patch: {body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now)}}}"}
        onSuccess:
          run:
            label: Reconcile
            patch: {body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now)}}}"}
            disabledWhen: spec.?suspend.orValue(false)
            disabledReason: It is suspended
            onSuccess: {toast: "Asked Flux to reconcile ${metadata.name}"}
  - fields:
      items:
        - {label: Source, value: {ref: "refOf(spec.sourceRef, metadata.namespace, 'source.toolkit.fluxcd.io')", showKind: true, health: true}}
        - label: Waits for
          value:
            chips: spec.?dependsOn.orValue([])
            item:
              text: item.name
              ref: "ref('kustomize.toolkit.fluxcd.io.v1.kustomizations', item.?namespace.orValue(metadata.namespace), item.name)"
              health: true
  - table:
      title: Applied
      rows: status.?inventory.entries.orValue([])
      let: {p: "row.id.split('_')"}
      columns:
        - label: Object
          value:
            ref: "{'group': let.p[size(let.p) - 2], 'kind': let.p[size(let.p) - 1], 'namespace': let.p[0], 'name': let.p[1]}"
            showKind: true
            health: true
  - tree:
      showRoot: false
      source:
        references:
          root: self
          follow: "item.?spec.dependsOn.orValue([]).map(d, ref('kustomize.toolkit.fluxcd.io.v1.kustomizations', d.?namespace.orValue(item.metadata.namespace), d.name))"
      empty: It waits for nothing
```

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/together/ready">ready</a></summary>

```text
detailTab "Together"
  button "Reconcile with source": patch, then patch Reconcile
  field "Source": {healthy: positive conditions met} GitRepository/flux-system
  field "Waits for": [{unhealthy: negative condition active} infrastructure] [{missing: Does not exist} cert-manager]
  table "Applied": Object
    row: {progressing: rollout in progress} Deployment checkout
    row: {missing: Does not exist} Service checkout
    row: {missing: Does not exist} Namespace shop
    row: {missing: Does not exist} Ingress checkout
  node "Kustomization infrastructure"
  node "Kustomization cert-manager": Does not exist, warn
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/flux-ui/together/suspended">suspended</a></summary>

```text
detailTab "Together"
  button "Reconcile with source": patch, then patch Reconcile, disabled Reconcile: It is suspended
  field "Source": {healthy: positive conditions met} GitRepository/flux-system
  field "Waits for": —
  table "Applied": Object
  empty: Nothing to show
  empty: It waits for nothing
```

</details>

## gateway-ui: gateway

```yaml
# Row 30 of docs/PLUGIN_UI.md, section 12: a Gateway, with the graph of the routes
# attached to it and the Services that they lead to, also those that are missing.
schema: ui/1.1
slot: detailTab
id: gateway
label: Routing
gvr: gateway.networking.k8s.io.v1.gateways
data:
  routes:
    lookupAll:
      gvr: gateway.networking.k8s.io.v1.httproutes
      filter: "item.spec.?parentRefs.orValue([]).exists(p, p.name == args.name && p.?namespace.orValue(item.metadata.namespace) == args.namespace)"
    args: {name: metadata.name, namespace: metadata.namespace}
blocks:
  - table:
      title: Listeners
      rows: spec.listeners
      let: {state: "status.?listeners.orValue([]).filter(l, l.name == row.name)"}
      columns:
        - {label: Name, value: {text: row.name}}
        - {label: Port, value: {number: row.port}}
        - {label: Protocol, value: {text: row.protocol}}
        - {label: Hostname, value: {text: "row.?hostname.orValue('*')"}}
        - {label: Routes, value: {number: "size(let.state) == 0 ? 0 : let.state[0].attachedRoutes"}}
      expand:
        blocks:
          - {conditions: "size(let.state) == 0 ? [] : let.state[0].conditions"}
  - section:
      title: Topology
      blocks:
        - graph:
            source:
              references:
                root: self
                follow: >-
                  item.kind == 'Gateway' ? data.routes.map(r, ref('gateway.networking.k8s.io.v1.httproutes', r.metadata.namespace, r.metadata.name))
                  : item.kind == 'HTTPRoute' ? item.spec.?rules.orValue([]).map(u, u.?backendRefs.orValue([])).flatten().map(b, refOf(b, item.metadata.namespace))
                  : []
            node:
              group: "${item.kind}"
              label: "${item.metadata.name}"
              badge:
                badge: "item.kind == 'Gateway' ? (isTrue(item, 'Programmed') ? 'Programmed' : 'Not programmed') : item.kind == 'HTTPRoute' ? (item.status.parents.all(p, isTrue({'status': p}, 'Accepted')) ? 'Accepted' : 'Refused') : ''"
                tone: "item.kind == 'HTTPRoute' && !item.status.parents.all(p, isTrue({'status': p}, 'Accepted')) ? 'error' : 'ok'"
  - repeat: data.routes
    as: route
    key: route.metadata.name
    empty: No routes
    blocks:
      - section:
          title: "${route.metadata.name}"
          collapsible: true
          blocks:
            - repeat: route.status.parents
              as: parent
              blocks: [{conditions: parent.conditions}]
```

<details><summary><a href="../../testdata/ui-conformance/models/gateway-ui/gateway/routes">routes</a></summary>

```text
detailTab "Routing"
  table "Listeners": Name | Port | Protocol | Hostname | Routes
    row: http | 80 | HTTP | * | 1
    row: https | 443 | HTTPS | *.shop.example.com | 2
      condition "ResolvedRefs": False, InvalidCertificateRef, Secret shop-tls not found, 2026-12-20T10:00:00Z
  section "Topology"
    node "Gateway public Programmed (ok)"
      line to "api"
      line to "web"
    node "HTTPRoute api Accepted (ok)"
      line to "api-canary"
      line to "api"
    node "HTTPRoute web Refused (error)"
      line to "api"
      line to "web"
    node "Service api-canary": Does not exist, warn
    node "Service api"
    node "Service web"
  section "api"
    condition "Accepted": True, Accepted, 2026-12-20T10:00:10Z
  section "web"
    condition "Accepted": False, NotAllowedByListeners, No listener allows routes from the namespace shop, 2026-12-20T10:00:10Z
```

</details>

## hello-plugin: hello-inspector

```yaml
# The experiment's port of examples/hello-plugin's HelloTab.svelte, in
# ui/1.0: a live view table of the Deployments in the object's namespace.
# host.cluster is a map now; its name is host.cluster.name.
schema: ui/1.0
slot: detailTab
id: hello-inspector
label: Hello
gvr: apps.v1.deployments
blocks:
  - text: "Cluster: ${host.cluster.name} · Namespace: ${metadata.namespace}"
    tone: neutral
  - text: All Deployments in this namespace, live.
    tone: neutral
  - table:
      view:
        gvr: apps.v1.deployments
        namespaces: "[metadata.namespace]"
      columns:
        - label: Name
          value: {text: metadata.name}
        - label: Namespace
          value: {text: metadata.namespace, tone: neutral}
        - label: Replicas
          value: {number: "spec.?replicas.orValue(0)"}
        - label: Ready
          value:
            number: "status.?readyReplicas.orValue(0)"
            tone: >-
              status.?readyReplicas.orValue(0) < spec.?replicas.orValue(0) ? 'error'
              : spec.?replicas.orValue(0) > 0 ? 'ok' : 'neutral'
        - label: Available
          value: {number: "status.?availableReplicas.orValue(0)"}
      empty: No deployments found
      footer: "${plural(total, 'deployment')} total"
```

<details><summary><a href="../../testdata/ui-conformance/models/hello-plugin/hello-inspector/default">default</a></summary>

```text
detailTab "Hello"
  text: Cluster: test · Namespace: shop
  text: All Deployments in this namespace, live.
  table: Name | Namespace | Replicas | Ready | Available
    rows: of apps.v1.deployments
    button "Open": open
  when empty: No deployments found
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/hello-plugin/hello-inspector/with-total">with-total</a></summary>

```text
detailTab "Hello"
  text: Cluster: test · Namespace: shop
  text: All Deployments in this namespace, live.
  table: Name | Namespace | Replicas | Ready | Available, 9 deployments total
    rows: of apps.v1.deployments
    button "Open": open
  when empty: No deployments found
```

</details>

## helm-ui: release

```yaml
# Row 24 of docs/PLUGIN_UI.md, section 12: a Helm release, as a page of the plugin:
# /c/<cluster>/p/helm-ui/release?namespace=shop&name=web. klados keeps the Secret of
# a release without its content, so a data function reads and unpacks it.
schema: ui/1.1
slot: page
id: release
label: "${params.?name.orValue('Helm release')}"
icon: package
data:
  history: {fn: history, args: {namespace: "params.?namespace.orValue('')", name: "params.?name.orValue('')"}}
  shown: {fn: revision, args: {namespace: "params.?namespace.orValue('')", name: "params.?name.orValue('')", revision: "params.?revision.orValue('')"}}
  before: {fn: revision, args: {namespace: "params.?namespace.orValue('')", name: "params.?name.orValue('')", revision: "params.?compare.orValue('')"}, when: "params.?compare.orValue('') != ''"}
blocks:
  - when: "params.?name.orValue('') == ''"
    emptyState: {icon: package, title: No release is chosen, body: Open one from the list of releases.}
  - when: "params.?name.orValue('') != ''"
    group:
      blocks:
        - fields:
            layout: inline
            items:
              - {label: Status, value: {badge: data.shown.status, tone: "{'deployed': 'ok', 'failed': 'error', 'superseded': 'neutral'}[?data.shown.status].orValue('info')"}}
              - {label: Chart, value: "data.shown.chart + ' ' + data.shown.version"}
              - {label: App version, value: "data.shown.?appVersion.orValue('')"}
              - {label: Revision, value: {number: data.shown.revision}}
              - {label: Updated, value: {time: data.shown.updated}}
        - when: "data.shown.status == 'failed'"
          callout: {tone: error, title: The last action failed, body: "${data.shown.?description.orValue('')}"}
        - tabs:
            - id: history
              label: History
              blocks:
                - table:
                    rows: data.history
                    rowKey: string(row.revision)
                    defaultSort: {column: revision, desc: true}
                    empty: No revisions
                    columns:
                      - {label: Revision, value: {number: row.revision}, align: start}
                      - {label: Status, value: {badge: row.status, tone: "{'deployed': 'ok', 'failed': 'error'}[?row.status].orValue('neutral')"}}
                      - {label: Chart version, value: {text: row.version, mono: true}}
                      - {label: Updated, value: {time: row.updated}}
                      - {label: Description, value: {text: "row.?description.orValue('')", maxLines: 0}}
                    rowActions:
                      - {id: show, label: Show, navigate: {to: page, page: release, params: {namespace: params.namespace, name: params.name, revision: string(row.revision)}}}
                      - id: compare
                        label: Compare
                        navigate: {to: page, page: release, tab: changes, params: {namespace: params.namespace, name: params.name, revision: "params.?revision.orValue('')", compare: string(row.revision)}}
            - id: changes
              label: "Changes since revision ${params.compare}"
              when: "params.?compare.orValue('') != ''"
              blocks:
                - diff: {left: data.before.manifest, right: data.shown.manifest}
                  leftLabel: "Revision ${data.before.revision}"
                  rightLabel: "Revision ${data.shown.revision}"
                  mode: unified
            - id: values
              label: Values
              blocks:
                - {code: data.shown.values, language: yaml}
            - id: manifest
              label: Manifest
              blocks:
                - {code: data.shown.manifest, language: yaml, maxLines: 60}
```

<details><summary><a href="../../testdata/ui-conformance/models/helm-ui/release/changes">changes</a></summary>

```text
page "web"
  field "Status": failed (error)
  field "Chart": web 1.5.1
  field "App version": 4.2
  field "Revision": 3
  field "Updated": 2026-12-19T08:15:00Z
  callout "The last action failed": error, Upgrade "web" failed: post-upgrade hooks failed: job web-migrate: BackoffLimitExceeded
  tab "History": open
    table: Revision | Status | Chart version | Updated | Description
      row: 1 | superseded | 1.4.0 | 2026-12-01T09:00:00Z | Install complete
        button "Show": navigate
        button "Compare": navigate
      row: 2 | superseded | 1.5.0 | 2026-12-12T14:30:00Z | Upgrade complete
        button "Show": navigate
        button "Compare": navigate
      row: 3 | failed (error) | 1.5.1 | 2026-12-19T08:15:00Z | Upgrade "web" failed: post-upgrade hooks failed: job web-migrate: BackoffLimitExceeded
        button "Show": navigate
        button "Compare": navigate
  tab "Changes since revision 2"
  tab "Values"
  tab "Manifest"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/helm-ui/release/deployed">deployed</a></summary>

```text
page "web"
  field "Status": deployed (ok)
  field "Chart": web 1.5.1
  field "App version": 4.2
  field "Revision": 3
  field "Updated": 2026-12-19T08:15:00Z
  tab "History": open
    table: Revision | Status | Chart version | Updated | Description
      row: 1 | superseded | 1.4.0 | 2026-12-01T09:00:00Z | Install complete
        button "Show": navigate
        button "Compare": navigate
      row: 2 | superseded | 1.5.0 | 2026-12-12T14:30:00Z | Upgrade complete
        button "Show": navigate
        button "Compare": navigate
      row: 3 | deployed (ok) | 1.5.1 | 2026-12-19T08:15:00Z | Upgrade complete
        button "Show": navigate
        button "Compare": navigate
  tab "Values"
  tab "Manifest"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/helm-ui/release/loading">loading</a></summary>

```text
page "web"
  field "Status": (loading)
  field "Chart": (loading)
  field "App version": (loading)
  field "Revision": (loading)
  field "Updated": (loading)
  callout: loading
  tab "History": open
    table: loading
  tab "Values"
  tab "Manifest"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/helm-ui/release/no-permission">no-permission</a></summary>

```text
page "web"
  field "Status": (error: data source shown failed: secrets is forbidden: User "dev" cannot list resource "secrets" in API group "" in the namespace "shop")
  field "Chart": (error: data source shown failed: secrets is forbidden: User "dev" cannot list resource "secrets" in API group "" in the namespace "shop")
  field "App version": (error: data source shown failed: secrets is forbidden: User "dev" cannot list resource "secrets" in API group "" in the namespace "shop")
  field "Revision": (error: data source shown failed: secrets is forbidden: User "dev" cannot list resource "secrets" in API group "" in the namespace "shop")
  field "Updated": (error: data source shown failed: secrets is forbidden: User "dev" cannot list resource "secrets" in API group "" in the namespace "shop")
  callout: error: data source shown failed: secrets is forbidden: User "dev" cannot list resource "secrets" in API group "" in the namespace "shop"
  tab "History": open
    table: error: data source history failed: secrets is forbidden: User "dev" cannot list resource "secrets" in API group "" in the namespace "shop"
  tab "Values"
  tab "Manifest"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/helm-ui/release/none-chosen">none-chosen</a></summary>

```text
page "Helm release"
  empty "No release is chosen": Open one from the list of releases.
```

</details>

## istio-ui: virtualservice

```yaml
# Row 31 of docs/PLUGIN_UI.md, section 12: an Istio VirtualService.
schema: ui/1.0
slot: detailTab
id: virtualservice
label: Routes
gvr: networking.istio.io.v1.virtualservices
data:
  rules:
    lookupAll: {gvr: networking.istio.io.v1.destinationrules, namespace: metadata.namespace}
let:
  messages: "status.?validationMessages.orValue([])"
blocks:
  - repeat: let.messages
    as: m
    blocks:
      - callout:
          tone: "{'ERROR': 'error', 'WARNING': 'warn'}[?m.?level.orValue('')].orValue('info')"
          title: "${m.?type.?code.orValue('')} ${m.?type.?name.orValue('')}"
          body: "${m.?message.orValue('')}"
          actions: [{label: What this means, external: "m.?documentationUrl.orValue('')", when: has(m.documentationUrl)}]
  - fields:
      items:
        - {label: Hosts, value: {chips: "spec.?hosts.orValue([])"}}
        - label: Gateways
          value:
            chips: "spec.?gateways.orValue(['mesh'])"
            item:
              text: "item == 'mesh' ? 'every sidecar (mesh)' : item"
              ref: "item == 'mesh' ? {} : ref('networking.istio.io.v1.gateways', item.contains('/') ? item.split('/')[0] : metadata.namespace, item.split('/')[size(item.split('/')) - 1])"
  - section:
      title: HTTP
      blocks:
        - repeat: "spec.?http.orValue([])"
          as: route
          empty: No HTTP routes
          blocks:
            - card:
                title: "${route.?name.orValue('Route ' + string(index + 1))}"
                blocks:
                  - when: has(route.match)
                    fields:
                      items:
                        - label: Matches
                          value:
                            chips: route.match
                            item: {text: "item.?uri.?prefix.optMap(p, p + '*').or(item.?uri.?exact).or(item.?uri.?regex).or(item.?name).orValue('other rules')"}
                  - when: "route.?match.orValue([]).exists(m, size(m) > 1 || !has(m.uri))"
                    code: route.match
                    title: All that it matches
                    maxLines: 10
                  - when: has(route.redirect)
                    fields: {items: [{label: Redirects to, value: "route.redirect.?authority.orValue('') + route.redirect.?uri.orValue('')"}]}
                  - when: "size(route.?route.orValue([])) > 0"
                    table:
                      rows: route.route
                      let:
                        # reviews, or reviews.shop.svc.cluster.local
                        host: row.destination.host.split('.')
                        rule: "sources.rules.state == 'ready' ? data.rules.filter(r, r.spec.host.split('.')[0] == row.destination.host.split('.')[0])[?0].orValue({}) : {}"
                        subset: "row.destination.?subset.orValue('')"
                      columns:
                        - {label: Service, value: {ref: "{'gvr': 'core.v1.services', 'namespace': let.host[?1].orValue(metadata.namespace), 'name': let.host[0], 'text': row.destination.host}"}}
                        - {label: Subset, value: {text: let.subset, tone: "sources.rules.state == 'ready' && let.subset != '' && !let.rule.?spec.?subsets.orValue([]).exists(s, s.name == let.subset) ? 'error' : 'neutral'"}}
                        - {label: Labels, value: {labels: "let.rule.?spec.?subsets.orValue([]).filter(s, s.name == let.subset)[?0].?labels.orValue({})", filterLink: false}}
                        - label: Weight
                          value:
                            meter: {value: "row.?weight.orValue(100)", max: "100"}
                            label: "${row.?weight.orValue(100)}%"
                            thresholds: []
                  - when: has(route.timeout) || has(route.retries) || has(route.fault)
                    fields:
                      layout: inline
                      items:
                        - {label: Timeout, value: {duration: route.timeout}, when: has(route.timeout)}
                        - {label: Retries, value: {number: route.retries.attempts}, when: has(route.retries)}
                        - {label: Injected faults, value: {badge: "route.fault.transformList(k, v, k).join(', ')", tone: warn}, when: has(route.fault)}
```

<details><summary><a href="../../testdata/ui-conformance/models/istio-ui/virtualservice/canary">canary</a></summary>

```text
detailTab "Routes"
  field "Hosts": [reviews.shop.svc.cluster.local] [reviews.example.com]
  field "Gateways": [every sidecar (mesh)] [istio-ingress/public]
  section "HTTP"
    card "canary"
      field "Matches": [/reviews*] [other rules]
      code "All that it matches": yaml
        | - uri:
        |     prefix: /reviews
        | - headers:
        |     end-user:
        |       exact: tester
      table: Service | Subset | Labels | Weight
        row: reviews | v2 | version=v2 | 20% 20%
        row: reviews.shop.svc.cluster.local | v1 | version=v1 | 80% 80%
      field "Timeout": 2s
      field "Retries": 3
    card "Route 2"
      table: Service | Subset | Labels | Weight
        row: reviews | v3 (error) | — | 100% 100%
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/istio-ui/virtualservice/messages">messages</a></summary>

```text
detailTab "Routes"
  callout "IST0101 ReferencedResourceNotFound": error
    button "What this means": external
  field "Hosts": [reviews.shop.svc.cluster.local] [reviews.example.com]
  field "Gateways": [every sidecar (mesh)] [istio-ingress/public]
  section "HTTP"
    card "Route 1"
      field "Matches": [/old]
      field "Redirects to": www.example.com/
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/istio-ui/virtualservice/no-permission">no-permission</a></summary>

```text
detailTab "Routes"
  field "Hosts": [reviews.shop.svc.cluster.local] [reviews.example.com]
  field "Gateways": [every sidecar (mesh)] [istio-ingress/public]
  section "HTTP"
    card "canary"
      field "Matches": [/reviews*] [other rules]
      code "All that it matches": yaml
        | - uri:
        |     prefix: /reviews
        | - headers:
        |     end-user:
        |       exact: tester
      table: Service | Subset | Labels | Weight
        row: reviews | v2 | — | 20% 20%
        row: reviews.shop.svc.cluster.local | v1 | — | 80% 80%
      field "Timeout": 2s
      field "Retries": 3
    card "Route 2"
      table: Service | Subset | Labels | Weight
        row: reviews | v3 | — | 100% 100%
```

</details>

## karpenter-ui: nodepool

```yaml
# Row 34 of docs/PLUGIN_UI.md, section 12: a Karpenter NodePool with its NodeClaims.
schema: ui/1.1
slot: detailTab
id: nodepool
label: Capacity
gvr: karpenter.sh.v1.nodepools
views:
  claims:
    gvr: karpenter.sh.v1.nodeclaims
    labelSelector: "{'karpenter.sh/nodepool': metadata.name}"
    facets: {ready: "conditionStatus(self, 'Ready')", drifted: "conditionStatus(self, 'Drifted')"}
    sums: {cores: {of: "status.?capacity.?cpu.orValue('0')", by: "metadata.?labels[?'node.kubernetes.io/instance-type'].orValue('unknown')"}}
let:
  limits: "spec.?limits.orValue({})"
  used: "status.?resources.orValue({})"
  disruption: "spec.?disruption.orValue({})"
blocks:
  - when: "conditionStatus(self, 'Ready') == 'False'"
    callout: {tone: error, title: This pool cannot start nodes, body: "${condition(self, 'Ready').?message.orValue('')}"}
  - stats:
      items:
        - {label: Nodes, value: {number: views.claims.count}, sub: "${views.claims.facets.ready[?'True'].orValue(0)} ready"}
        - {label: Drifted, value: {number: "views.claims.facets.drifted[?'True'].orValue(0)"}, tone: "views.claims.facets.drifted[?'True'].orValue(0) > 0 ? 'warn' : 'neutral'"}
        - {label: Weight, value: {number: "spec.?weight.orValue(0)"}}
  - section:
      title: Limits
      blocks:
        - when: size(let.limits) == 0
          text: "This pool has no limits: it grows as long as pods wait for a node."
          tone: warn
        - when: size(let.limits) > 0
          table:
            rows: "let.limits.transformList(k, v, {'name': k, 'limit': v, 'used': let.used[?k].orValue('0'), 'unit': k == 'cpu' ? 'cpu' : k == 'nodes' || k == 'pods' ? 'count' : 'bytes'})"
            columns:
              - {label: Resource, value: {text: row.name, mono: true, maxLines: 0}}
              - {label: Used, value: {quantity: row.used, unit: row.unit}}
              - {label: Limit, value: {quantity: row.limit, unit: row.unit}}
              - label: Share
                value:
                  meter: {value: row.used, max: row.limit}
                  label: "${percent(row.used, row.limit)}%"
  - when: "views.claims.state != 'forbidden' && views.claims.count > 0"
    table:
      title: Capacity by instance type
      rows: "views.claims.sums.cores.transformList(type, cpu, {'type': type, 'cpu': cpu})"
      rowKey: row.type
      defaultSort: {column: cpu, desc: true}
      columns:
        - {label: Instance type, value: {text: row.type, mono: true, maxLines: 0}}
        - {label: CPU, value: {quantity: row.cpu, unit: cpu}}
  - section:
      title: Disruption
      blocks:
        - fields:
            layout: inline
            items:
              - {label: Consolidates, value: {text: "let.disruption.?consolidationPolicy.orValue('WhenEmptyOrUnderutilized')", maxLines: 0}}
              - {label: After, value: "let.disruption.?consolidateAfter.orValue('0s')"}
              - {label: Nodes live for, value: "spec.template.spec.?expireAfter.orValue('720h')"}
        - table:
            title: Budgets
            rows: "let.disruption.?budgets.orValue([{'nodes': '10%'}])"
            columns:
              - {label: At most, value: row.nodes}
              - {label: Reasons, value: {chips: "row.?reasons.orValue(['any'])"}}
              - {label: From, value: {text: "row.?schedule.orValue('')", mono: true, empty: always}}
              - {label: For, value: {duration: "row.?duration.orValue('')"}}
  - table:
      title: Requirements
      rows: "spec.template.spec.?requirements.orValue([])"
      columns:
        - {label: Key, value: {text: row.key, mono: true, maxLines: 0}}
        - {label: Operator, value: row.operator}
        - {label: Values, value: {chips: "row.?values.orValue([])"}}
  - table:
      title: "Nodes (${total})"
      view: claims
      empty: This pool has no nodes now
      columns:
        - {label: Name, value: metadata.name}
        - {label: Node, value: {ref: "ref('core.v1.nodes', '', self.?status.?nodeName.orValue(''))"}, sortBy: "self.?status.?nodeName.orValue('')"}
        - {label: Type, value: "metadata.?labels['node.kubernetes.io/instance-type'].orValue('')"}
        - {label: Zone, value: "metadata.?labels['topology.kubernetes.io/zone'].orValue('')"}
        - {label: Ready, value: {badge: "conditionStatus(self, 'Ready')"}}
        - {label: Age, value: {time: metadata.creationTimestamp}}
  - conditions: null
```

<details><summary><a href="../../testdata/ui-conformance/models/karpenter-ui/nodepool/loading">loading</a></summary>

```text
detailTab "Capacity"
  field "Nodes": (loading)
  field "Drifted": (loading)
  field "Weight": 10
  section "Limits"
    table: Resource | Used | Limit | Share
      row: cpu | 188 cores | 200 cores | 94% 94% (error)
      row: memory | 512 GiB | 800 GiB | 64% 64%
  table: loading
  section "Disruption"
    field "Consolidates": WhenEmptyOrUnderutilized
    field "After": 1m
    field "Nodes live for": 720h
    table "Budgets": At most | Reasons | From | For
      row: 10% | [any] | always | —
      row: 0 | [Drifted] [Underutilized] | 0 9 * * mon-fri | 8h
  table "Requirements": Key | Operator | Values
    row: karpenter.sh/capacity-type | In | [spot] [on-demand]
    row: kubernetes.io/arch | In | [amd64]
    row: karpenter.k8s.aws/instance-generation | Gt | [5]
  table: Name | Node | Type | Zone | Ready | Age
    rows: of karpenter.sh.v1.nodeclaims
    button "Open": open
  when empty: This pool has no nodes now
  condition "ValidationSucceeded": True, ValidationSucceeded, 2026-11-01T00:00:00Z
  condition "NodeClassReady": True, NodeClassReady, 2026-11-01T00:00:00Z
  condition "Ready": True, Ready, 2026-11-01T00:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/karpenter-ui/nodepool/nearly-full">nearly-full</a></summary>

```text
detailTab "Capacity"
  field "Nodes": 12, 11 ready
  field "Drifted": 2, warn
  field "Weight": 10
  section "Limits"
    table: Resource | Used | Limit | Share
      row: cpu | 188 cores | 200 cores | 94% 94% (error)
      row: memory | 512 GiB | 800 GiB | 64% 64%
  table "Capacity by instance type": Instance type | CPU
    row: c7g.4xlarge | 32 cores
    row: m7i.2xlarge | 64 cores
    row: unknown | 0
  section "Disruption"
    field "Consolidates": WhenEmptyOrUnderutilized
    field "After": 1m
    field "Nodes live for": 720h
    table "Budgets": At most | Reasons | From | For
      row: 10% | [any] | always | —
      row: 0 | [Drifted] [Underutilized] | 0 9 * * mon-fri | 8h
  table "Requirements": Key | Operator | Values
    row: karpenter.sh/capacity-type | In | [spot] [on-demand]
    row: kubernetes.io/arch | In | [amd64]
    row: karpenter.k8s.aws/instance-generation | Gt | [5]
  table: Name | Node | Type | Zone | Ready | Age
    rows: of karpenter.sh.v1.nodeclaims
    button "Open": open
  when empty: This pool has no nodes now
  condition "ValidationSucceeded": True, ValidationSucceeded, 2026-11-01T00:00:00Z
  condition "NodeClassReady": True, NodeClassReady, 2026-11-01T00:00:00Z
  condition "Ready": True, Ready, 2026-11-01T00:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/karpenter-ui/nodepool/no-permission">no-permission</a></summary>

```text
detailTab "Capacity"
  field "Nodes": (unavailable: You are not permitted to list these)
  field "Drifted": (unavailable: You are not permitted to list these)
  field "Weight": 10
  section "Limits"
    table: Resource | Used | Limit | Share
      row: cpu | 188 cores | 200 cores | 94% 94% (error)
      row: memory | 512 GiB | 800 GiB | 64% 64%
  section "Disruption"
    field "Consolidates": WhenEmptyOrUnderutilized
    field "After": 1m
    field "Nodes live for": 720h
    table "Budgets": At most | Reasons | From | For
      row: 10% | [any] | always | —
      row: 0 | [Drifted] [Underutilized] | 0 9 * * mon-fri | 8h
  table "Requirements": Key | Operator | Values
    row: karpenter.sh/capacity-type | In | [spot] [on-demand]
    row: kubernetes.io/arch | In | [amd64]
    row: karpenter.k8s.aws/instance-generation | Gt | [5]
  table: Name | Node | Type | Zone | Ready | Age
    rows: of karpenter.sh.v1.nodeclaims
    button "Open": open
  when empty: This pool has no nodes now
  condition "ValidationSucceeded": True, ValidationSucceeded, 2026-11-01T00:00:00Z
  condition "NodeClassReady": True, NodeClassReady, 2026-11-01T00:00:00Z
  condition "Ready": True, Ready, 2026-11-01T00:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/karpenter-ui/nodepool/not-ready">not-ready</a></summary>

```text
detailTab "Capacity"
  callout "This pool cannot start nodes": error, NodeClass default is not found on the cluster
  field "Nodes": 0, 0 ready
  field "Drifted": 0
  field "Weight": 0
  section "Limits"
    text: This pool has no limits: it grows as long as pods wait for a node.
  section "Disruption"
    field "Consolidates": WhenEmptyOrUnderutilized
    field "After": 0s
    field "Nodes live for": 720h
    table "Budgets": At most | Reasons | From | For
      row: 10% | [any] | always | —
  table "Requirements": Key | Operator | Values
    row: karpenter.sh/capacity-type | In | [spot] [on-demand]
    row: kubernetes.io/arch | In | [amd64]
    row: karpenter.k8s.aws/instance-generation | Gt | [5]
  table: Name | Node | Type | Zone | Ready | Age
    rows: of karpenter.sh.v1.nodeclaims
    button "Open": open
  when empty: This pool has no nodes now
  condition "Ready": False, NodeClassReadinessUnknown, NodeClass default is not found on the cluster, 2026-12-20T10:00:00Z
```

</details>

## keda-ui: scaledobject

```yaml
# Row 37 of docs/PLUGIN_UI.md, section 12: a KEDA ScaledObject.
schema: ui/1.0
slot: detailTab
id: scaledobject
label: Scaling
gvr: keda.sh.v1alpha1.scaledobjects
data:
  hpa:
    lookup: {gvr: autoscaling.v2.horizontalpodautoscalers, namespace: metadata.namespace, name: "status.?hpaName.orValue('keda-hpa-' + metadata.name)"}
let:
  annotations: "metadata.?annotations.orValue({})"
  paused: "let.annotations[?'autoscaling.keda.sh/paused'].orValue('') == 'true' || 'autoscaling.keda.sh/paused-replicas' in let.annotations"
  most: "spec.?maxReplicaCount.orValue(100)"
blocks:
  - when: let.paused
    callout:
      tone: warn
      title: Scaling is paused
      body: "${let.annotations[?'autoscaling.keda.sh/paused-replicas'].optMap(n, 'KEDA keeps ' + n + ' replicas.').orValue('KEDA keeps the number of replicas as it is.')}"
  - when: "conditionStatus(self, 'Fallback') == 'True'"
    callout: {tone: error, title: KEDA cannot read a metric and uses the fallback, body: "${condition(self, 'Fallback').?message.orValue('')}"}
  - fields:
      items:
        - label: Replicas
          value:
            meter: {value: "data.hpa.?status.?currentReplicas.orValue(0)", max: let.most}
            markers: [{at: "data.hpa.?status.?desiredReplicas.orValue(0)", label: desired}]
            thresholds: []
        - {label: Range, value: "string(spec.?minReplicaCount.orValue(0)) + ' to ' + string(let.most)"}
        - {label: Target, value: {ref: "{'apiVersion': spec.scaleTargetRef.?apiVersion.orValue('apps/v1'), 'kind': spec.scaleTargetRef.?kind.orValue('Deployment'), 'namespace': metadata.namespace, 'name': spec.scaleTargetRef.name}", showKind: true}}
        - {label: HPA, value: {ref: "data.hpa == null ? {} : ref('autoscaling.v2.horizontalpodautoscalers', metadata.namespace, data.hpa.metadata.name)", empty: Not created}}
        - {label: Polling interval, value: {duration: "spec.?pollingInterval.orValue(30)"}}
        - {label: Cooldown, value: {duration: "spec.?cooldownPeriod.orValue(300)"}}
        - {label: Last active, value: {time: "status.?lastActiveTime.orValue('')", empty: never}}
  - table:
      title: Triggers
      rows: spec.triggers
      columns:
        - {label: Type, value: {badge: row.type, tone: neutral}}
        - {label: Name, value: "row.?name.orValue('')"}
        - {label: Settings, value: {labels: row.metadata, filterLink: false}}
        - {label: Authentication, value: {ref: "has(row.authenticationRef) ? {'group': 'keda.sh', 'kind': row.authenticationRef.?kind.orValue('TriggerAuthentication'), 'namespace': metadata.namespace, 'name': row.authenticationRef.name} : {}"}}
  - when: "size(status.?health.orValue({})) > 0"
    table:
      title: Health of the metrics
      rows: "status.health.transformList(name, h, {'name': name, 'status': h.?status.orValue(''), 'failures': h.?numberOfFailures.orValue(0)})"
      columns:
        - {label: Metric, value: {text: row.name, mono: true, maxLines: 0}}
        - {label: Status, value: {badge: row.status, tone: "row.status == 'Happy' ? 'ok' : row.status == 'Failing' ? 'error' : 'neutral'"}}
        - {label: Failures in a row, value: {number: row.failures}}
  - conditions: null
    # With nothing to do a trigger is not active, which is no problem.
    polarity: {Active: neutral, Fallback: negative, Paused: negative}
  - actions:
      - id: pause
        label: Pause
        icon: pause
        when: "!let.paused"
        dialog: pause
      - id: resume
        label: Resume
        icon: play
        intent: primary
        when: let.paused
        patch: {body: "{'metadata': {'annotations': {'autoscaling.keda.sh/paused': null, 'autoscaling.keda.sh/paused-replicas': null}}}"}
dialogs:
  pause:
    title: "Pause the scaling of ${metadata.name}"
    size: s
    form:
      inputs:
        - id: how
          label: Meanwhile
          type: select
          style: radio
          options: [{value: keep, label: Keep the replicas as they are}, {value: set, label: Set a number of replicas}]
          default: "'keep'"
        - {id: replicas, label: Replicas, type: number, min: 0, max: 1000, default: "0", required: true, when: input.how == 'set'}
    submit:
      label: Pause
      patch:
        body: "{'metadata': {'annotations': input.how == 'set' ? {'autoscaling.keda.sh/paused-replicas': string(input.replicas)} : {'autoscaling.keda.sh/paused': 'true'}}}"
```

<details><summary><a href="../../testdata/ui-conformance/models/keda-ui/scaledobject/active">active</a></summary>

```text
detailTab "Scaling"
  field "Replicas": 30% 6 / 20
  field "Range": 0 to 20
  field "Target": Deployment orders-worker
  field "HPA": keda-hpa-orders
  field "Polling interval": 15s
  field "Cooldown": 5m
  field "Last active": 2026-12-20T11:58:00Z
  table "Triggers": Type | Name | Settings | Authentication
    row: kafka | lag | bootstrapServers=kafka.shop.svc:9092 consumerGroup=orders lagThreshold=50 topic=orders | kafka
    row: cron | — | desiredReplicas=3 end=0 18 * * 1-5 start=0 8 * * 1-5 timezone=Europe/Riga | —
  table "Health of the metrics": Metric | Status | Failures in a row
    row: s0-kafka-orders | Happy (ok) | 0
  condition "Ready": True, ScaledObjectReady, ScaledObject is defined correctly and is ready for scaling
  condition "Active": True, ScalerActive, Scaling is performed because triggers are active
  condition "Fallback": False, NoFallbackFound, No fallbacks are active on this scaled object
  condition "Paused": Unknown
  button "Pause": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/keda-ui/scaledobject/fallback">fallback</a></summary>

```text
detailTab "Scaling"
  callout "KEDA cannot read a metric and uses the fallback": error, error getting metrics for trigger 0: kafka: client has run out of available brokers
  field "Replicas": 20% 4 / 20
  field "Range": 0 to 20
  field "Target": Deployment orders-worker
  field "HPA": keda-hpa-orders
  field "Polling interval": 15s
  field "Cooldown": 5m
  field "Last active": 2026-12-20T11:58:00Z
  table "Triggers": Type | Name | Settings | Authentication
    row: kafka | lag | bootstrapServers=kafka.shop.svc:9092 consumerGroup=orders lagThreshold=50 topic=orders | kafka
    row: cron | — | desiredReplicas=3 end=0 18 * * 1-5 start=0 8 * * 1-5 timezone=Europe/Riga | —
  table "Health of the metrics": Metric | Status | Failures in a row
    row: s0-kafka-orders | Failing (error) | 12
  condition "Ready": False, TriggerError, Triggers defined in ScaledObject are not working correctly
  condition "Active": Unknown, UnkownState, No further information available
  condition "Fallback": True, FallbackExists, error getting metrics for trigger 0: kafka: client has run out of available brokers
  button "Pause": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/keda-ui/scaledobject/loading">loading</a></summary>

```text
detailTab "Scaling"
  field "Replicas": (loading)
  field "Range": 0 to 20
  field "Target": Deployment orders-worker
  field "HPA": (loading)
  field "Polling interval": 15s
  field "Cooldown": 5m
  field "Last active": 2026-12-20T11:58:00Z
  table "Triggers": Type | Name | Settings | Authentication
    row: kafka | lag | bootstrapServers=kafka.shop.svc:9092 consumerGroup=orders lagThreshold=50 topic=orders | kafka
    row: cron | — | desiredReplicas=3 end=0 18 * * 1-5 start=0 8 * * 1-5 timezone=Europe/Riga | —
  table "Health of the metrics": Metric | Status | Failures in a row
    row: s0-kafka-orders | Happy (ok) | 0
  condition "Ready": True, ScaledObjectReady, ScaledObject is defined correctly and is ready for scaling
  condition "Active": True, ScalerActive, Scaling is performed because triggers are active
  condition "Fallback": False, NoFallbackFound, No fallbacks are active on this scaled object
  condition "Paused": Unknown
  button "Pause": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/keda-ui/scaledobject/pause">pause</a></summary>

```text
detailTab "Scaling"
  dialog "Pause the scaling of orders"
    input "Meanwhile": select, set
    input "Replicas": number, 2, required
    button "Pause": patch
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/keda-ui/scaledobject/paused">paused</a></summary>

```text
detailTab "Scaling"
  callout "Scaling is paused": warn, KEDA keeps 0 replicas.
  field "Replicas": 0% 0 / 20
  field "Range": 0 to 20
  field "Target": Deployment orders-worker
  field "HPA": Not created
  field "Polling interval": 15s
  field "Cooldown": 5m
  field "Last active": never
  table "Triggers": Type | Name | Settings | Authentication
    row: kafka | lag | bootstrapServers=kafka.shop.svc:9092 consumerGroup=orders lagThreshold=50 topic=orders | kafka
    row: cron | — | desiredReplicas=3 end=0 18 * * 1-5 start=0 8 * * 1-5 timezone=Europe/Riga | —
  condition "Paused": True, ScaledObjectPaused, ScaledObject is paused
  button "Resume": patch
```

</details>

## kyverno-ui: overview

```yaml
# Row 29 of docs/PLUGIN_UI.md, section 12: all policy reports, of which a large
# cluster has one for each object. The host counts and adds them up.
schema: ui/1.1
slot: page
id: overview
label: Policy reports
icon: shield-check
views:
  reports:
    gvr: wgpolicyk8s.io.v1alpha2.policyreports
    # A policy counts as often as a report has a failure of it.
    facets: {policy: "self.?results.orValue([]).map(r, r.result == 'fail', r.policy)"}
    sums:
      fail: "self.?summary.?fail.orValue(0)"
      warn: "self.?summary.?warn.orValue(0)"
      pass: "self.?summary.?pass.orValue(0)"
      failIn: {of: "self.?summary.?fail.orValue(0)", by: metadata.namespace}
  cluster:
    gvr: wgpolicyk8s.io.v1alpha2.clusterpolicyreports
    sums: {fail: "self.?summary.?fail.orValue(0)"}
  failing:
    gvr: wgpolicyk8s.io.v1alpha2.policyreports
    filter: "self.?summary.?fail.orValue(0) > 0"
let:
  namespaces: "views.reports.sums.failIn.transformList(ns, n, n > 0, {'namespace': ns, 'n': n})"
  policies: "views.reports.facets.policy.transformList(p, n, {'policy': p, 'n': n})"
blocks:
  - stats:
      items:
        - {label: Failures, value: {number: views.reports.sums.fail}, tone: "views.reports.sums.fail > 0 ? 'error' : 'ok'", sub: "in ${plural(views.reports.count, 'report')}"}
        - {label: Warnings, value: {number: views.reports.sums.warn}, tone: "views.reports.sums.warn > 0 ? 'warn' : 'neutral'"}
        - {label: Passes, value: {number: views.reports.sums.pass}}
        - {label: Failures of cluster-wide objects, value: {number: views.cluster.sums.fail, when: "views.cluster.state != 'forbidden'"}, tone: "views.cluster.sums.fail > 0 ? 'error' : 'neutral'"}
  - table:
      title: Failures by policy
      rows: let.policies
      rowKey: row.policy
      defaultSort: {column: failures, desc: true}
      empty: {emptyState: {icon: check, title: Nothing fails}}
      columns:
        - {label: Policy, value: {text: row.policy, maxLines: 0}}
        - {label: Failures, value: {number: row.n}}
  - when: "views.reports.missing.policy > 0"
    text: "${plural(views.reports.missing.policy, 'failure')} of other policies not shown."
  - table:
      title: Failures by namespace
      rows: let.namespaces
      rowKey: row.namespace
      defaultSort: {column: failures, desc: true}
      empty: {emptyState: {icon: check, title: Nothing fails}}
      columns:
        - {label: Namespace, value: {text: row.namespace, maxLines: 0}}
        - {label: Failures, value: {number: row.n}}
      onRowClick: {label: Reports, navigate: {to: list, gvr: wgpolicyk8s.io.v1alpha2.policyreports, namespaces: "[row.namespace]"}}
  - table:
      title: "Reports with failures (${total})"
      view: failing
      columns:
        - {label: Kind, value: "self.?scope.?kind.orValue('')"}
        - {label: Name, value: "self.?scope.?name.orValue(metadata.name)"}
        - {label: Namespace, value: metadata.namespace}
        - {label: Fail, value: {number: self.summary.fail, tone: error}}
        - {label: Warn, value: {number: "self.summary.?warn.orValue(0)"}}
      empty: Nothing fails
```

<details><summary><a href="../../testdata/ui-conformance/models/kyverno-ui/overview/failing">failing</a></summary>

```text
page "Policy reports"
  field "Failures": 342, in 4210 reports, error
  field "Warnings": 77, warn
  field "Passes": 38,211
  field "Failures of cluster-wide objects": 3, error
  table "Failures by policy": Policy | Failures
    row: disallow-latest-tag | 201
    row: require-limits | 98
    row: require-run-as-nonroot | 43
  table "Failures by namespace": Namespace | Failures
    row: billing | 90
      button "Reports": navigate
    row: monitoring | 1
      button "Reports": navigate
    row: shop | 251
      button "Reports": navigate
  table: Kind | Name | Namespace | Fail | Warn
    rows: of wgpolicyk8s.io.v1alpha2.policyreports
    button "Open": open
  when empty: Nothing fails
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/kyverno-ui/overview/loading">loading</a></summary>

```text
page "Policy reports"
  field "Failures": (loading)
  field "Warnings": (loading)
  field "Passes": (loading)
  field "Failures of cluster-wide objects": (loading)
  table: loading
  text: loading
  table: loading
  table: Kind | Name | Namespace | Fail | Warn
    rows: of wgpolicyk8s.io.v1alpha2.policyreports
    button "Open": open
  when empty: Nothing fails
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/kyverno-ui/overview/well">well</a></summary>

```text
page "Policy reports"
  field "Failures": 0, in 12 reports, ok
  field "Warnings": 0
  field "Passes": 48
  table "Failures by policy": Policy | Failures
  empty "Nothing fails"
  table "Failures by namespace": Namespace | Failures
  empty "Nothing fails"
  table: Kind | Name | Namespace | Fail | Warn
    rows: of wgpolicyk8s.io.v1alpha2.policyreports
    button "Open": open
  when empty: Nothing fails
```

</details>

## kyverno-ui: report

```yaml
# Row 29 of docs/PLUGIN_UI.md, section 12: a policy report, about one object or a
# whole namespace.
schema: ui/1.0
slot: detailTab
id: report
label: Results
gvr: wgpolicyk8s.io.v1alpha2.policyreports
let:
  sum: "self.?summary.orValue({})"
  results: "self.?results.orValue([])"
blocks:
  - when: has(self.scope)
    fields:
      items:
        - {label: About, value: {ref: "refOf(self.scope, metadata.namespace)", showKind: true}}
  - stats:
      items:
        - {label: Fail, value: {number: "let.sum.?fail.orValue(0)"}, tone: "let.sum.?fail.orValue(0) > 0 ? 'error' : 'neutral'"}
        - {label: Warn, value: {number: "let.sum.?warn.orValue(0)"}, tone: "let.sum.?warn.orValue(0) > 0 ? 'warn' : 'neutral'"}
        - {label: Error, value: {number: "let.sum.?error.orValue(0)"}, tone: "let.sum.?error.orValue(0) > 0 ? 'error' : 'neutral'"}
        - {label: Pass, value: {number: "let.sum.?pass.orValue(0)"}}
        - {label: Skip, value: {number: "let.sum.?skip.orValue(0)"}}
  - table:
      title: "Results (${total})"
      rows: let.results
      paged: true
      empty: {emptyState: {icon: check, title: No policy says anything about this}}
      columns:
        - label: Result
          value: {badge: row.result, tone: "{'pass': 'ok', 'fail': 'error', 'error': 'error', 'warn': 'warn'}[?row.result].orValue('neutral')"}
          sortBy: "{'fail': 0, 'error': 1, 'warn': 2, 'skip': 3}[?row.result].orValue(4)"
        - label: Severity
          value: {badge: "row.?severity.orValue('')", tone: "{'critical': 'error', 'high': 'error', 'medium': 'warn'}[?row.?severity.orValue('')].orValue('neutral')"}
        - {label: Policy, value: {text: row.policy, maxLines: 0}}
        - {label: Rule, value: {text: "row.?rule.orValue('')", maxLines: 0}}
        - {label: Message, value: {text: "row.?message.orValue('')", maxLines: 0}}
      defaultSort: {column: result}
```

<details><summary><a href="../../testdata/ui-conformance/models/kyverno-ui/report/empty">empty</a></summary>

```text
detailTab "Results"
  field "Fail": 0
  field "Warn": 0
  field "Error": 0
  field "Pass": 0
  field "Skip": 0
  table "Results (0)": Result | Severity | Policy | Rule | Message
  empty "No policy says anything about this"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/kyverno-ui/report/failing">failing</a></summary>

```text
detailTab "Results"
  field "About": Deployment/web
  field "Fail": 1, error
  field "Warn": 1, warn
  field "Error": 0
  field "Pass": 2
  field "Skip": 0
  table "Results (4)": Result | Severity | Policy | Rule | Message
    row: fail (error) | high (error) | require-run-as-nonroot | run-as-non-root | validation error: Running as root is not allowed. Either the field spec.securityContext.runAsNonRoot must be set to true, or each container must set it. rule run-as-non-root failed at path /spec/template/spec/securityContext/runAsNonRoot/
    row: warn (warn) | low | require-requests-limits | validate-resources | validation warning: CPU and memory limits are recommended.
    row: pass (ok) | — | require-probes | readiness | validation rule 'readiness' passed.
    row: pass (ok) | medium (warn) | disallow-latest-tag | require-image-tag | validation rule 'require-image-tag' passed.
```

</details>

## load-ui: load

```yaml
# Two drawings that no other block gives, of data functions: the pods of a node by
# what they ask for, and where the time of a program goes.
schema: ui/1.1
slot: detailTab
id: load
label: Load
gvr: core.v1.nodes
data:
  load: {fn: load}
  profile: {fn: profile}
blocks:
  - picture: data.load
    size: full
    regions:
      - {id: pod, label: "Open pod ${item.pod}", open: "ref('core.v1.pods', item.namespace, item.pod)"}
      - {id: drained, label: Move away, disabledWhen: "true", disabledReason: The node is being drained, dialog: free}
      - {id: free, label: What fits here, dialog: free, params: {cpu: item.cpu}}
  - section:
      title: Profile of the kubelet
      blocks:
        - picture: data.profile
          regions:
            - {id: search, label: "Copy the name", copy: item.label}
dialogs:
  free:
    title: Free on ${metadata.name}
    blocks:
      - text: "Pods that ask for less than ${params.?cpu.orValue('0')} CPU fit on this node."
```

<details><summary><a href="../../testdata/ui-conformance/models/load-ui/load/hostile">hostile</a></summary>

```text
detailTab "Load"
  picture "What is left of a hostile drawing": full
  section "Profile of the kubelet"
    picture: error: ui/node.yaml:21:20: the picture cannot be drawn: its svg has a DOCTYPE with declarations
  note: Not drawn in a picture: <a>, <animate>, <foreignObject>, <image>, <script>, <style>, url().
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/load-ui/load/loading">loading</a></summary>

```text
detailTab "Load"
  picture: loading
  section "Profile of the kubelet"
    picture: error: data source profile failed: profile timed out after 2s
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/load-ui/load/pods">pods</a></summary>

```text
detailTab "Load"
  picture "The CPU that each pod of the node asks for, as an area. 2 of 8 cores are free.": full
    region "web-7d4b9c-2xkqp"
      button "Open pod web-7d4b9c-2xkqp": open
    region "postgres-0"
      button "Open pod postgres-0": open
    region "node-exporter-4x8sd"
      button "Open pod node-exporter-4x8sd": open
    region "kube-proxy-lk2vz"
      button "Open pod kube-proxy-lk2vz": open
    region "fluent-bit-x7k2m"
      button "Open pod fluent-bit-x7k2m": open
    region "evicting-pod"
      button "Move away": dialog, disabled The node is being drained
    region "web-7d4b9c-9fjwl"
      button "Open pod web-7d4b9c-9fjwl": open
    region "Free, 2 cores"
      button "What fits here": dialog
  section "Profile of the kubelet"
    picture "A flame graph of the kubelet. Three quarters of its time go to syncLoop.": l
      region "grpc.Invoke"
        button "Copy the name": copy
      region "ensureImage"
        button "Copy the name": copy
      region "http.Get"
        button "Copy the name": copy
      region "SyncPod"
        button "Copy the name": copy
      region "probeManager"
        button "Copy the name": copy
      region "cgroups.Stat"
        button "Copy the name": copy
      region "readdir"
        button "Copy the name": copy
      region "syncPod"
        button "Copy the name": copy
      region "housekeeping"
        button "Copy the name": copy
      region "scanobject"
        button "Copy the name": copy
      region "syncLoop"
        button "Copy the name": copy
      region "gcBgMarkWorker"
        button "Copy the name": copy
      region "kubelet"
        button "Copy the name": copy
```

</details>

## node-annotator: node-annotator-cluster-health

```yaml
# ClusterHealthOverlay.svelte, the command overlay. The experiment's
# commandOverlay slot is a command palette entry that opens a dialog in
# ui/1.0. The aggregate comes from the Wasm data function clusterHealth
# (data.health); the node table is a host View.
schema: ui/1.0
slot: command
id: node-annotator-cluster-health
label: Cluster Node Health
data:
  health: {fn: clusterHealth}
action:
  label: Cluster Node Health
  icon: heart-pulse
  dialog: health
dialogs:
  health:
    title: Cluster Node Health
    size: l
    blocks:
      - fields:
          layout: inline
          items:
            - label: Nodes Ready
              value:
                text: "string(data.health.ready) + ' / ' + string(data.health.total)"
                tone: "data.health.ready == data.health.total ? 'ok' : 'error'"
            - label: Unique Taint Keys
              value: {number: "size(data.health.taintKeys)"}
            - label: Cluster
              value: {text: host.cluster.name}
      - section:
          title: Nodes
          blocks:
            - table:
                view: {gvr: core.v1.nodes}
                columns:
                  - label: Name
                    value: {text: metadata.name}
                  - label: Readiness
                    value:
                      badge: plugins.nodeAnnotator.readinessSummary
                      tone: >-
                        plugins.nodeAnnotator.readinessSummary == 'Ready' ? 'ok'
                        : plugins.nodeAnnotator.readinessSummary == 'Unknown' ? 'neutral' : 'error'
                  - label: Taints
                    value: {number: plugins.nodeAnnotator.taintCount}
      - when: "size(data.health.taintKeys) > 0"
        section:
          title: Taint Key Breakdown
          blocks:
            - table:
                rows: data.health.taintKeys
                columns:
                  - label: Key
                    value: {text: row.key, tone: error}
                  - label: Effects
                    value: {chips: row.effects, empty: "—", tone: neutral}
                  - label: Nodes
                    value: {number: row.count}
```

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-annotator-cluster-health/action">action</a></summary>

```text
command "Cluster Node Health"
  button "Cluster Node Health": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-annotator-cluster-health/dialog">dialog</a></summary>

```text
command "Cluster Node Health"
  dialog "Cluster Node Health"
    field "Nodes Ready": 3 / 5 (error)
    field "Unique Taint Keys": 2
    field "Cluster": test
    section "Nodes"
      table: Name | Readiness | Taints
        rows: of core.v1.nodes
        button "Open": open
      when empty: Nothing to show
    section "Taint Key Breakdown"
      table: Key | Effects | Nodes
        row: dedicated (error) | [NoSchedule] | 1
        row: node.kubernetes.io/unreachable (error) | [NoExecute] [NoSchedule] | 1
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-annotator-cluster-health/dialog-failed">dialog-failed</a></summary>

```text
command "Cluster Node Health"
  dialog "Cluster Node Health"
    field "Nodes Ready": (error: data source health failed: k8s.list nodes: forbidden)
    field "Unique Taint Keys": (error: data source health failed: k8s.list nodes: forbidden)
    field "Cluster": test
    section "Nodes"
      table: Name | Readiness | Taints
        rows: of core.v1.nodes
        button "Open": open
      when empty: Nothing to show
    section: error: data source health failed: k8s.list nodes: forbidden
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-annotator-cluster-health/dialog-pending">dialog-pending</a></summary>

```text
command "Cluster Node Health"
  dialog "Cluster Node Health"
    field "Nodes Ready": (loading)
    field "Unique Taint Keys": (loading)
    field "Cluster": test
    section "Nodes"
      table: Name | Readiness | Taints
        rows: of core.v1.nodes
        button "Open": open
      when empty: Nothing to show
    section: loading
```

</details>

## node-annotator: node-copy-name

```yaml
# NodeContextItem.svelte: a context menu item that copies the node name.
schema: ui/1.0
slot: contextMenu
id: node-copy-name
label: Copy Node Name
gvr: core.v1.nodes
action:
  label: Copy node name
  icon: copy
  copy: metadata.name
```

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-copy-name/default">default</a></summary>

```text
contextMenu "Copy Node Name"
  button "Copy node name": copy
```

</details>

## node-annotator: maintenance-note

```yaml
# A form in klados' create dialog, for ConfigMaps. The plugin proposes the object;
# the user sees its YAML, and klados creates it.
schema: ui/1.0
slot: createForm
id: maintenance-note
label: Maintenance note
gvr: core.v1.configmaps
blocks:
  - text: A note for whoever looks at the nodes while you work on them.
  - form:
      id: note
      inputs:
        - {id: name, label: Name, type: text, format: dns1123Subdomain, required: true, default: "'maintenance'"}
        - {id: namespace, label: Namespace, type: namespacePicker, required: true, placeholder: Where}
        - {id: note, label: Note, type: textarea, required: true, maxLength: 500}
        - {id: urgent, label: Urgent, type: toggle}
      submit:
        label: Create note
        apply:
          object: >-
            {'apiVersion': 'v1', 'kind': 'ConfigMap',
             'metadata': {'name': input.name, 'namespace': input.namespace, 'labels': {'node-annotator.klados.io/note': 'true'}},
             'data': {'note': input.note, 'urgent': string(input.urgent)}}
```

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/maintenance-note/default">default</a></summary>

```text
createForm "Maintenance note"
  text: A note for whoever looks at the nodes while you work on them.
  form "note"
    input "Name": text, maintenance, required
    input "Namespace": namespacePicker, required, This field is required.
    input "Note": textarea, required, This field is required.
    input "Urgent": toggle
    button "Create note": apply
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/maintenance-note/typed">typed</a></summary>

```text
createForm "Maintenance note"
  text: A note for whoever looks at the nodes while you work on them.
  form "note"
    input "Name": text, swap, required
    input "Namespace": namespacePicker, shop, required
    input "Note": textarea, Disk is swapped
on Monday, required
    input "Urgent": toggle, true
    button "Create note": apply
```

</details>

## node-annotator: node-annotator-header

```yaml
# NodeHeaderWidget.svelte: muted text with a tooltip.
schema: ui/1.0
slot: headerWidget
id: node-annotator-header
label: Node Annotator
value:
  text: "'◈ Annotator'"
  tone: neutral
  tooltip: "'Node Annotator plugin active'"
```

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-annotator-header/default">default</a></summary>

```text
headerWidget "Node Annotator"
  value: ◈ Annotator {Node Annotator plugin active}
```

</details>

## node-annotator: node-annotator-info

```yaml
# NodeAnnotation.svelte. The component recomputed readiness and the taint
# count from the object because a tab could not read plugin output; a
# template reads plugins.nodeAnnotator like any overview field.
schema: ui/1.0
slot: detailTab
id: node-annotator-info
label: Annotations
gvr: core.v1.nodes
blocks:
  - section:
      title: This Node
      blocks:
        - fields:
            layout: inline
            items:
              - label: Readiness
                value:
                  badge: plugins.nodeAnnotator.readinessSummary
                  tone: "plugins.nodeAnnotator.readinessSummary == 'Ready' ? 'ok' : 'error'"
              - label: Taint Count
                value: {number: plugins.nodeAnnotator.taintCount}
        - when: "size(spec.?taints.orValue([])) > 0"
          fields:
            items:
              - label: Taints
                value:
                  chips: spec.taints
                  item:
                    text: "item.key + (item.?value.orValue('') != '' ? '=' + item.value : '') + ':' + item.effect"
                    tone: "item.effect == 'NoExecute' ? 'error' : 'warn'"
  - table:
      title: "All Nodes (${total})"
      view: {gvr: core.v1.nodes}
      columns:
        - label: Name
          value: {text: metadata.name}
        - label: Readiness
          value:
            badge: plugins.nodeAnnotator.readinessSummary
            tone: >-
              plugins.nodeAnnotator.readinessSummary == 'Ready' ? 'ok'
              : plugins.nodeAnnotator.readinessSummary == 'Unknown' ? 'neutral' : 'error'
        - label: Taints
          value: {number: plugins.nodeAnnotator.taintCount}
      empty: No nodes found
```

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-annotator-info/output-pending">output-pending</a></summary>

```text
detailTab "Annotations"
  section "This Node"
    field "Readiness": (loading)
    field "Taint Count": (loading)
    field "Taints": [node.kubernetes.io/not-ready:NoExecute] [node.kubernetes.io/unreachable:NoExecute] [node.kubernetes.io/unreachable:NoSchedule]
  table: Name | Readiness | Taints
    rows: of core.v1.nodes
    button "Open": open
  when empty: No nodes found
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-annotator-info/worker-a">worker-a</a></summary>

```text
detailTab "Annotations"
  section "This Node"
    field "Readiness": Ready (ok)
    field "Taint Count": 0
  table: Name | Readiness | Taints
    rows: of core.v1.nodes
    button "Open": open
  when empty: No nodes found
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-annotator-info/worker-b">worker-b</a></summary>

```text
detailTab "Annotations"
  section "This Node"
    field "Readiness": Ready (ok)
    field "Taint Count": 2
    field "Taints": [dedicated=gpu:NoSchedule] [nvidia.com/gpu:NoSchedule]
  table "All Nodes (5)": Name | Readiness | Taints
    rows: of core.v1.nodes
    button "Open": open
  when empty: No nodes found
```

</details>

## node-annotator: node-usage

```yaml
# Not migrated from a component: charts, a metric data source and Markdown as the
# host reads them.
schema: ui/1.0
slot: detailTab
id: node-usage
label: Usage
gvr: core.v1.nodes
data:
  alerts: {metric: {query: 'ALERTS{alertstate="firing",node="${metadata.name}"}'}}
  load: {metric: {query: 'node_load1{node="${metadata.name}"}', type: range, range: 15m}}
blocks:
  - when: "data.alerts.size() > 0"
    callout:
      title: "${string(data.alerts.size())} alerts fire"
      tone: warn
      body:
        markdown: |
          ${data.alerts.map(a, '- **' + a.labels.alertname + '** (' + a.labels.severity + ')').join('\n')}

          See the [runbooks](https://runbooks.example.com/node).
  - fields:
      items:
        - {label: Load, value: {sparkline: {metric: load}}}
        - {label: Load now, value: {number: "data.load[0].points[data.load[0].points.size() - 1].v"}}
  - chart:
      kind: area
      series:
        - {label: CPU, usage: cpu}
        - {label: Requested, query: 'sum(kube_pod_container_resource_requests{resource="cpu",node="${metadata.name}"})', unit: cpu}
      markers:
        - {value: "quantity(status.allocatable.cpu)", label: allocatable, tone: warn}
  - chart:
      kind: stackedArea
      unit: bytes
      height: s
      series:
        - {label: Memory, query: 'sum by (namespace) (container_memory_working_set_bytes{node="${metadata.name}",container!=""})'}
```

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-usage/in-trouble">in-trouble</a></summary>

```text
detailTab "Usage"
  field "Load": (error: ui/node-usage.yaml:10:27: Prometheus refuses the query: 1:5: parse error)
  field "Load now": (error: ui/node-usage.yaml:10:27: Prometheus refuses the query: 1:5: parse error)
  chart: area, auto, 6h
    series "CPU": 2 points
    series "Requested": 0 points, error: ui/node-usage.yaml:29:38: Prometheus refuses the query: 1:5: parse error
  chart: stackedArea, bytes, 6h
    series "Memory": 0 points, loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-usage/no-prometheus">no-prometheus</a></summary>

```text
detailTab "Usage"
  callout: unavailable: data source alerts is unavailable: klados found no Prometheus on this cluster
  field "Load": (unavailable: data source load is unavailable: klados found no Prometheus on this cluster)
  field "Load now": (unavailable: data source load is unavailable: klados found no Prometheus on this cluster)
  chart: area, auto, 1h
    series "CPU": 2 points
    series "Requested": 0 points, unavailable: klados found no Prometheus on this cluster
  chart: stackedArea, bytes, 1h
    series "Memory": 0 points, unavailable: klados found no Prometheus on this cluster
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-usage/ready">ready</a></summary>

```text
detailTab "Usage"
  callout "2 alerts fire": warn, NodeDiskFull (critical) x y (<b>) See the runbooks.
  field "Load": sparkline of
  field "Load now": 1.50
  chart: area, auto, 1h
    series "CPU": 3 points
    series "Requested": 3 points
  chart: stackedArea, bytes, 1h
    series "Memory shop": 3 points
    series "Memory kube-system": 3 points
```

</details>

## node-annotator: settings

```yaml
# The plugin's settings page. Values, defaults and rules are those of
# extensions.settings.schema in the manifest; an input is a setting by its id.
schema: ui/1.0
slot: settings
id: settings
label: Settings
blocks:
  - form:
      id: settings
      inputs:
        - {id: refreshInterval, label: Refresh interval, type: number, help: "Seconds between two looks at a node"}
        - {id: showTaintCount, label: Show the taint count, type: toggle}
        - id: healthThreshold
          label: A node is healthy when it is
          type: select
          style: radio
          options:
            - {value: any, label: There}
            - {value: ready, label: Ready}
            - {value: ready-no-pressure, label: "Ready, and under no pressure"}
        - {id: highlightColor, label: Highlight color, type: text}
        - {id: useToken, label: Report with a token, type: toggle}
        - {id: token, label: Token, type: text, sensitive: true, required: true, when: input.useToken}
      submit: {label: Save, saveSettings: true}
```

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/settings/first">first</a></summary>

```text
settings "Settings"
  form "settings"
    input "Refresh interval": number, 30, Seconds between two looks at a node
    input "Show the taint count": toggle, true
    input "A node is healthy when it is": select, ready
    input "Highlight color": text, #22c55e
    input "Report with a token": toggle, true
    input "Token": text, required, This field is required.
    button "Save": saveSettings
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/settings/saved">saved</a></summary>

```text
settings "Settings"
  form "settings"
    input "Refresh interval": number, 45, Seconds between two looks at a node
    input "Show the taint count": toggle, false
    input "A node is healthy when it is": select, ready
    input "Highlight color": text
    input "Report with a token": toggle, true
    input "Token": text, Saved. Type to replace it.
    button "Save": saveSettings
```

</details>

## node-annotator: node-annotator-status

```yaml
# NodeStatusWidget.svelte: muted text. The component hard-coded the version.
schema: ui/1.0
slot: statusBar
id: node-annotator-status
label: Node Annotator
value:
  text: "'Node Annotator v' + host.plugin.version"
  tone: neutral
```

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-annotator-status/default">default</a></summary>

```text
statusBar "Node Annotator"
  value: Node Annotator v0.1.0
```

</details>

## node-annotator: node-taint-overview

```yaml
# NodeTaintBadge.svelte, an overview field: "N taints", red when N > 0.
schema: ui/1.0
slot: overviewField
id: node-taint-overview
label: Taints
gvr: core.v1.nodes
value:
  badge: "plural(size(spec.?taints.orValue([])), 'taint')"
  tone: "size(spec.?taints.orValue([])) > 0 ? 'error' : 'neutral'"
```

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-taint-overview/worker-a">worker-a</a></summary>

```text
overviewField "Taints"
  value: 0 taints
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-taint-overview/worker-c">worker-c</a></summary>

```text
overviewField "Taints"
  value: 3 taints (error)
```

</details>

## node-annotator: taints

```yaml
# NodeTaintCell.svelte, a list column: the count from the enricher, red when
# N > 0, the readiness summary as its tooltip. The experiment's pixel width
# is a width word in ui/1.0, and sort is sortBy.
schema: ui/1.0
slot: listColumn
id: taints
label: Taints
gvr: core.v1.nodes
width: s
value:
  badge: "plural(plugins.nodeAnnotator.taintCount, 'taint')"
  tone: "plugins.nodeAnnotator.taintCount > 0 ? 'error' : 'neutral'"
  tooltip: plugins.nodeAnnotator.readinessSummary
sortBy: plugins.nodeAnnotator.taintCount
```

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/taints/output-unavailable">output-unavailable</a></summary>

```text
listColumn "Taints"
  value: (unavailable: plugin node-annotator is unavailable for this kind)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/taints/worker-c">worker-c</a></summary>

```text
listColumn "Taints"
  value: 3 taints (error) {NotReady:KubeletNotReady}
```

</details>

## parts-ui: pod

```yaml
# A value and an action of a fragment, wherever one goes.
schema: ui/1.1
slot: detailTab
id: pod
label: Parts
gvr: core.v1.pods
let:
  containers: "status.?containerStatuses.orValue([])"
blocks:
  - fields:
      items:
        - {label: Phase, value: {include: state, params: {word: status.phase}}}
        - {label: Ready, value: {include: state, params: {word: "status.conditions.filter(c, c.type == 'Ready')[?0].status.orValue('')"}}}
  - table:
      rows: let.containers
      empty: No containers yet
      columns:
        - {label: Container, value: {text: row.name}}
        - label: State
          value:
            include: state
            params:
              word: "has(row.state.running) ? 'Running' : has(row.state.waiting) ? 'Waiting' : 'Terminated'"
              why: "row.state.?waiting.reason.orValue(row.state.?terminated.reason.orValue(''))"
  - actions:
      - {include: mark, params: {of: self, as: "'seen'"}}
      - {include: mark, id: broken, params: {of: self, as: "'broken'"}}
```

Its fragment `mark`:

```yaml
schema: ui/1.1
params:
  of: {type: map}
  as: {type: string}
action:
  label: "Mark as ${params.as}"
  target: params.of
  patch: {body: "{'metadata': {'annotations': {'example.com/mark': params.as}}}"}
  disabledWhen: "params.of.metadata.?annotations[?'example.com/mark'].orValue('') == params.as"
  disabledReason: "It is marked as ${params.as}"
  confirm: "Mark ${params.of.metadata.name} as ${params.as}?"
```

Its fragment `state`:

```yaml
# How this plugin shows the state of anything: its word, its tone and why.
schema: ui/1.1
params:
  word: {type: string}
  why: {type: string, required: false, default: "''"}
value:
  badge: "params.word == '' ? 'Unknown' : params.word"
  tone: "{'Running': 'ok', 'True': 'ok', 'Waiting': 'warn', 'Terminated': 'error'}[?params.word].orValue('neutral')"
  tooltip: params.why
```

<details><summary><a href="../../testdata/ui-conformance/models/parts-ui/pod/in-trouble">in-trouble</a></summary>

```text
detailTab "Parts"
  field "Phase": Pending
  field "Ready": Unknown
  table: Container | State
    row: web | Waiting (warn) {ImagePullBackOff}
    row: sidecar | Running (ok)
  button "Mark as seen": patch, asks Mark web-7d9f8 as seen?
  button "Mark as broken": patch, disabled It is marked as broken, asks Mark web-7d9f8 as broken?
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/parts-ui/pod/ready">ready</a></summary>

```text
detailTab "Parts"
  field "Phase": Running (ok)
  field "Ready": True (ok)
  table: Container | State
  empty: No containers yet
  button "Mark as seen": patch, asks Mark web-7d9f8 as seen?
  button "Mark as broken": patch, asks Mark web-7d9f8 as broken?
```

</details>

## prometheus-ui: rule

```yaml
# Row 32 of docs/PLUGIN_UI.md, section 12: a PrometheusRule with what fires now. A
# query takes one value for a label, not a list, so it asks for all alerts.
schema: ui/1.1
slot: detailTab
id: rule
label: Rules
gvr: monitoring.coreos.com.v1.prometheusrules
data:
  alerts: {metric: {query: 'ALERTS{alertstate=~"firing|pending",alertname=~"${spec.?groups.orValue([]).map(g, g.?rules.orValue([])).flatten().filter(r, has(r.alert)).map(r, r.alert)}"}'}, refresh: 30s}
let:
  mine: "sources.alerts.failed ? [] : data.alerts"
  firing: "let.mine.filter(a, a.labels.alertstate == 'firing')"
  counts: "let.firing.countBy(a, a.labels.alertname)"
blocks:
  - when: sources.alerts.failed
    callout: {tone: info, title: Whether an alert fires is not known, body: "${sources.alerts.problem}"}
  - when: size(let.firing) > 0
    callout:
      tone: error
      title: "${plural(size(let.firing), 'alert')} firing"
      body: "${let.counts.transformList(name, n, name).join(', ')}"
  - repeat: "spec.?groups.orValue([])"
    as: group
    key: group.name
    empty: No groups
    blocks:
      - section:
          title: "${group.name}"
          description: "${has(group.interval) ? 'Every ' + group.interval : ''}"
          collapsible: true
          blocks:
            - table:
                rows: "group.?rules.orValue([])"
                rowKey: "row.?alert.or(row.?record).orValue('') + string(index)"
                empty: No rules
                let:
                  states: "has(row.alert) ? let.mine.filter(a, a.labels.alertname == row.alert).map(a, a.labels.alertstate) : []"
                columns:
                  - {label: Rule, value: {text: "row.?alert.or(row.?record).orValue('')", maxLines: 0}}
                  - label: State
                    value:
                      badge: "!has(row.alert) ? '' : sources.alerts.failed ? 'Unknown' : 'firing' in let.states ? 'Firing' : 'pending' in let.states ? 'Pending' : 'Inactive'"
                      tone: "'firing' in let.states ? 'error' : 'pending' in let.states ? 'warn' : 'neutral'"
                  - {label: Severity, value: {badge: "row.?labels.?severity.orValue('')", tone: "{'critical': 'error', 'warning': 'warn'}[?row.?labels.?severity.orValue('')].orValue('neutral')"}}
                  - {label: For, value: {duration: "row.?for.orValue('')"}}
                expand:
                  blocks:
                    - {code: row.expr, wrap: true}
                    - when: has(row.annotations)
                      markdown: "row.annotations.?description.or(row.annotations.?message).or(row.annotations.?summary).orValue('')"
                      expr: true
                    - when: has(row.annotations.runbook_url)
                      actions: [{label: Runbook, icon: book-open, external: row.annotations.runbook_url}]
```

<details><summary><a href="../../testdata/ui-conformance/models/prometheus-ui/rule/firing">firing</a></summary>

```text
detailTab "Rules"
  callout "2 alerts firing": error, ShopErrorRateHigh
  section "shop.rules": Every 1m
    table: Rule | State | Severity | For
      row: ShopErrorRateHigh | Firing (error) | critical (error) | 10m
      row: ShopQueueLong | Pending (warn) | warning (warn) | 30m
      row: job:http_requests:rate5m | — | — | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/prometheus-ui/rule/loading">loading</a></summary>

```text
detailTab "Rules"
  callout: loading
  section "shop.rules": Every 1m
    table: Rule | State | Severity | For
      row: ShopErrorRateHigh | (loading) | critical (error) | 10m
      row: ShopQueueLong | (loading) | warning (warn) | 30m
      row: job:http_requests:rate5m | (loading) | — | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/prometheus-ui/rule/no-prometheus">no-prometheus</a></summary>

```text
detailTab "Rules"
  callout "Whether an alert fires is not known": info, data source alerts is unavailable: This cluster has no Prometheus that klados knows
  section "shop.rules": Every 1m
    table: Rule | State | Severity | For
      row: ShopErrorRateHigh | Unknown | critical (error) | 10m
      row: ShopQueueLong | Unknown | warning (warn) | 30m
      row: job:http_requests:rate5m | — | — | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/prometheus-ui/rule/open">open</a></summary>

```text
detailTab "Rules"
  section "shop.rules": Every 1m
    table: Rule | State | Severity | For
      row: ShopErrorRateHigh | Inactive | critical (error) | 10m
        code: text
          | sum(rate(http_requests_total{job="web",code=~"5.."}[5m])) / sum(rate(http_requests_total{job="web"}[5m])) > 0.05
        text: More than 5% of the requests to web fail.
        button "Runbook": external
      row: ShopQueueLong | Inactive | warning (warn) | 30m
      row: job:http_requests:rate5m | — | — | —
```

</details>

## scaler: scale

```yaml
schema: ui/1.0
slot: detailTab
id: scale
label: Scale
gvr: apps.v1.deployments
data:
  pools: {lookup: {gvr: core.v1.configmaps, namespace: metadata.namespace, name: "'pools'"}}
blocks:
  - form:
      id: scale
      inputs:
        - {id: auto, label: Autoscale, type: toggle}
        - {id: replicas, label: Replicas, type: number, default: spec.replicas, min: 0, max: 10, required: true, disabledWhen: input.auto, disabledReason: Set by the autoscaler}
        - {id: most, label: At most, type: number, when: input.auto, required: true, help: Pods the autoscaler may start}
        - {id: pool, label: Node pool, type: select, options: "data.pools.data.map(k, {'value': k, 'label': data.pools.data[k]})"}
        - {id: zone, label: Zone, type: select, style: radio, when: "input.pool != ''", options: "[input.pool + '-a', input.pool + '-b']"}
        - {id: memory, label: Memory, type: quantity, unit: bytes, max: 4Gi}
        - {id: labels, label: Labels, type: keyValue, keyFormat: labelKey}
        - {id: reason, label: Reason, type: textarea, validate: [{rule: "input.reason != 'test'", message: "Say more than ${input.reason}."}]}
        - {id: token, label: Approval token, type: text, sensitive: true, validate: [{rule: "input.token == '' || input.token.startsWith('ok-')", message: This is no approval.}]}
      validate:
        - {rule: "input.replicas < 5 || input.reason != ''", message: "${input.replicas} replicas need a reason."}
      submit: {label: Scale, patch: {body: "{'spec': {'replicas': input.replicas}}"}}
```

<details><summary><a href="../../testdata/ui-conformance/models/scaler/scale/disabled">disabled</a></summary>

```text
detailTab "Scale"
  form "scale"
    input "Autoscale": toggle, true
    input "Replicas": number, 3, required, disabled Set by the autoscaler
    input "At most": number, required, This field is required., Pods the autoscaler may start
    input "Node pool": select, gone, “gone” is no longer available. Choose again.
    input "Zone": select
    input "Memory": quantity
    input "Labels": keyValue
    input "Reason": textarea
    input "Approval token": text
    button "Scale": patch
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/scaler/scale/loading">loading</a></summary>

```text
detailTab "Scale"
  form "scale"
    input "Autoscale": toggle
    input "Replicas": number, 7, required
    input "Node pool": select, disabled
    input "Memory": quantity
    input "Labels": keyValue
    input "Reason": textarea
    input "Approval token": text
    button "Scale": patch
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/scaler/scale/open">open</a></summary>

```text
detailTab "Scale"
  form "scale"
    input "Autoscale": toggle
    input "Replicas": number, 3, required
    input "Node pool": select
    input "Memory": quantity
    input "Labels": keyValue
    input "Reason": textarea
    input "Approval token": text
    button "Scale": patch
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/scaler/scale/read-only">read-only</a></summary>

```text
detailTab "Scale"
  read-only: Read-only mode is on for prod
  form "scale"
    input "Autoscale": toggle, disabled Read-only mode is on for prod
    input "Replicas": number, 7, required, disabled Read-only mode is on for prod
    input "Node pool": select, disabled Read-only mode is on for prod
    input "Memory": quantity, disabled Read-only mode is on for prod
    input "Labels": keyValue, disabled Read-only mode is on for prod
    input "Reason": textarea, disabled Read-only mode is on for prod
    input "Approval token": text, disabled Read-only mode is on for prod
    error: 7 replicas need a reason.
    button "Scale": patch, disabled Read-only mode is on for prod
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/scaler/scale/typed">typed</a></summary>

```text
detailTab "Scale"
  form "scale"
    input "Autoscale": toggle, false
    input "Replicas": number, 12, required, Must be at most 10.
    input "Node pool": select, spot
    input "Zone": select, big-a, “big-a” is no longer available. Choose again.
    input "Memory": quantity, 512m, m is a fraction of a byte. Use Mi or M.
    input "Labels": keyValue, {"team a":"x"}, Key “team a”: Not a label key. Use letters, digits, “-”, “_” and “.”, after a DNS name and “/” if it has a prefix.
    input "Reason": textarea, test, Say more than test.
    input "Approval token": text, This is no approval.
    button "Scale": patch
```

</details>

## scaler: tools

```yaml
schema: ui/1.0
slot: detailTab
id: tools
label: Tools
gvr: apps.v1.deployments
blocks:
  - actions:
      - {label: Scale, dialog: scale, intent: primary}
      - {label: Copy settings, dialog: copy, params: {name: "metadata.name + '-settings'"}}
dialogs:
  scale:
    title: Scale ${metadata.name}
    size: s
    form:
      layout: grid
      inputs:
        - {id: least, label: At least, type: number, default: "1", min: 0, required: true}
        - {id: most, label: At most, type: number, default: spec.replicas, min: 0, max: 10, required: true}
      validate: [{rule: input.least <= input.most, message: "${input.least} at least cannot be more than ${input.most} at most."}]
    submit: {label: Scale, patch: {body: "{'spec': {'replicas': input.most}, 'metadata': {'annotations': {'scaler/least': string(input.least)}}}"}}
    submitLabel: Scale
  copy:
    title: Copy the settings of ${metadata.name}
    blocks: [{text: Makes a ConfigMap of what the deployment has now., tone: neutral}]
    steps:
      - id: name
        title: Name
        inputs:
          - {id: name, label: Name, type: text, format: dns1123Subdomain, default: params.name, required: true}
          - {id: limit, label: Only some settings, type: toggle}
        validate: [{rule: input.name != metadata.name, message: "${input.name} is the deployment's own name."}]
      - id: which
        title: Settings
        when: input.limit
        inputs:
          - {id: keys, label: Settings, type: multiSelect, style: checkboxes, options: [image, env, resources], required: true}
      - id: sum
        title: Summary
        inputs: []
        blocks:
          - fields:
              items:
                - {label: Name, value: {text: input.name}}
                - {label: Settings, value: {text: "input.keys == null ? 'All' : input.keys.join(', ')"}}
    submit:
      label: Copy settings
      apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': input.name, 'namespace': metadata.namespace}, 'data': {'keys': input.keys == null ? 'all' : input.keys.join(',')}}"}
    submitLabel: Create
```

<details><summary><a href="../../testdata/ui-conformance/models/scaler/tools/copy">copy</a></summary>

```text
detailTab "Tools"
  dialog "Copy the settings of checkout"
    text: Makes a ConfigMap of what the deployment has now.
    step "Name"
      input "Name": text, checkout-settings, required
      input "Only some settings": toggle
    step "Summary"
      field "Name": checkout-settings
      field "Settings": All
    button "Copy settings": apply
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/scaler/tools/copy-read-only">copy-read-only</a></summary>

```text
detailTab "Tools"
  read-only: Read-only mode is on for prod
  dialog "Copy the settings of checkout"
    text: Makes a ConfigMap of what the deployment has now.
    step "Name"
      input "Name": text, copy, required, disabled Read-only mode is on for prod
      input "Only some settings": toggle, false, disabled Read-only mode is on for prod
    step "Summary"
      field "Name": copy
      field "Settings": All
    button "Copy settings": apply, disabled Read-only mode is on for prod
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/scaler/tools/copy-some">copy-some</a></summary>

```text
detailTab "Tools"
  dialog "Copy the settings of checkout"
    text: Makes a ConfigMap of what the deployment has now.
    step "Name"
      input "Name": text, copy, required
      input "Only some settings": toggle, true
    step "Settings"
      input "Settings": multiSelect, ["image","env"], required
    step "Summary"
      field "Name": copy
      field "Settings": image, env
    button "Copy settings": apply
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/scaler/tools/copy-wrong">copy-wrong</a></summary>

```text
detailTab "Tools"
  dialog "Copy the settings of checkout"
    text: Makes a ConfigMap of what the deployment has now.
    step "Name"
      input "Name": text, checkout, required
      input "Only some settings": toggle, false
      error: checkout is the deployment's own name.
    step "Summary"
      field "Name": checkout
      field "Settings": All
    button "Copy settings": apply
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/scaler/tools/scale-wrong">scale-wrong</a></summary>

```text
detailTab "Tools"
  dialog "Scale checkout"
    input "At least": number, 5, required
    input "At most": number, 4, required
    error: 5 at least cannot be more than 4 at most.
    button "Scale": patch
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/scaler/tools/tab">tab</a></summary>

```text
detailTab "Tools"
  button "Scale": dialog
  button "Copy settings": dialog
```

</details>

## velero-ui: backup

```yaml
# Row 33 of docs/PLUGIN_UI.md, section 12: a Velero Backup. Its log is a file in the
# object store: Velero gives an address of it for a DownloadRequest.
schema: ui/1.1
slot: detailTab
id: backup
label: Backup
gvr: velero.io.v1.backups
tick: 1m
data:
  log:
    lookup: {gvr: velero.io.v1.downloadrequests, namespace: metadata.namespace, name: metadata.name + '-log'}
let:
  phase: "status.?phase.orValue('New')"
  bad: "let.phase in ['Failed', 'PartiallyFailed', 'FailedValidation', 'FinalizingPartiallyFailed', 'WaitingForPluginOperationsPartiallyFailed']"
  at: "let.phase in ['New', 'FailedValidation'] ? 0 : let.phase.startsWith('WaitingForPluginOperations') ? 2 : let.phase.startsWith('Finalizing') ? 3 : let.phase == 'Completed' || let.phase == 'PartiallyFailed' ? 4 : 1"
  done: "let.phase in ['Completed', 'PartiallyFailed']"
  link: "data.log.?status.?downloadURL.orValue('')"
blocks:
  - when: let.bad
    callout:
      tone: "let.phase.endsWith('PartiallyFailed') ? 'warn' : 'error'"
      title: "${let.phase == 'FailedValidation' ? 'Velero refuses this backup' : let.phase == 'PartiallyFailed' ? 'Some of it could not be backed up' : 'The backup failed'}"
      body: "${status.?failureReason.orValue(status.?validationErrors.orValue([]).join(' '))}${status.?errors.orValue(0) > 0 ? plural(status.errors, 'error') + ' in its log.' : ''}"
  - steps: "['Validate', 'Back up', 'Wait for plugins', 'Finalize']"
    current: let.at
    failed: let.bad && !let.done
  - fields:
      items:
        - {label: Phase, value: {badge: let.phase, tone: "let.phase.endsWith('PartiallyFailed') ? 'warn' : let.bad ? 'error' : toneOf(let.phase)"}}
        - label: Items
          when: has(status.progress)
          value:
            value: "status.progress.?itemsBackedUp.orValue(0)"
            max: "status.progress.?totalItems.orValue(0)"
            label: "${status.progress.?itemsBackedUp.orValue(0)} of ${status.progress.?totalItems.orValue(0)}"
        - {label: Errors, value: {number: "status.?errors.orValue(0)", tone: "status.?errors.orValue(0) > 0 ? 'error' : 'neutral'"}}
        - {label: Warnings, value: {number: "status.?warnings.orValue(0)", tone: "status.?warnings.orValue(0) > 0 ? 'warn' : 'neutral'"}}
        - {label: Started, value: {time: "status.?startTimestamp.orValue('')", empty: not yet}}
        - label: Took
          when: has(status.completionTimestamp)
          value: {duration: "t(status.completionTimestamp) - t(status.startTimestamp)"}
        - {label: Expires, value: {time: "status.?expiration.orValue('')"}}
        - {label: Namespaces, value: {chips: "spec.?includedNamespaces.orValue(['*']).map(n, n == '*' ? 'all' : n)"}}
        - {label: Location, value: {ref: "ref('velero.io.v1.backupstoragelocations', metadata.namespace, spec.?storageLocation.orValue('default'))"}}
  - actions:
      - {id: restore, label: Restore, icon: rotate-ccw, intent: primary, dialog: restore, disabledWhen: "!let.done", disabledReason: Only a backup that ended can be restored}
      - id: ask-log
        label: Get the log
        when: let.link == '' || t(data.log.status.expiration) < host.now
        disabledWhen: "!let.done && let.phase != 'Failed' || data.log != null"
        disabledReason: "${data.log != null ? 'Velero prepares it' : 'The log is there when the backup ended'}"
        apply:
          object: >-
            {'apiVersion': 'velero.io/v1', 'kind': 'DownloadRequest', 'metadata': {'name': metadata.name + '-log', 'namespace': metadata.namespace},
             'spec': {'target': {'kind': 'BackupLog', 'name': metadata.name}}}
      - {id: open-log, label: Download the log, icon: download, when: "let.link != '' && t(data.log.status.expiration) >= host.now", external: let.link}
  - when: "let.link != '' && t(data.log.status.expiration) >= host.now"
    text: "The address of the log expires ${time(data.log.status.expiration)}."
  - table:
      title: Restores
      view:
        gvr: velero.io.v1.restores
        namespaces: "[metadata.namespace]"
        filter: spec.?backupName.orValue('') == args.name
        args: {name: metadata.name}
      empty: Nobody restored it
      columns:
        - {label: Name, value: {ref: "ref('velero.io.v1.restores', metadata.namespace, metadata.name)"}, sortBy: metadata.name}
        - {label: Phase, value: {badge: "status.?phase.orValue('New')"}}
        - {label: Started, value: {time: "status.?startTimestamp.orValue('')"}}
        - {label: Errors, value: {number: "status.?errors.orValue(0)"}}
        - {label: Warnings, value: {number: "status.?warnings.orValue(0)"}}
dialogs:
  restore:
    title: "Restore ${metadata.name}"
    form:
      inputs:
        - {id: name, label: Name, type: text, format: dns1123Subdomain, required: true, default: "metadata.name + '-restore'"}
        - id: namespaces
          label: Namespaces
          type: multiSelect
          style: checkboxes
          allowCustom: true
          options: "spec.?includedNamespaces.orValue([]).filter(n, n != '*')"
          help: None chosen restores all that the backup has.
        - id: policy
          label: Objects that exist already
          type: select
          style: radio
          options: [{value: none, label: Leave them as they are}, {value: update, label: Update them to the backup}]
          default: "'none'"
    submit:
      label: Restore
      apply:
        object: >-
          {'apiVersion': 'velero.io/v1', 'kind': 'Restore', 'metadata': {'name': input.name, 'namespace': metadata.namespace},
           'spec': {'backupName': metadata.name, 'includedNamespaces': size(input.namespaces) == 0 ? ['*'] : input.namespaces, 'existingResourcePolicy': input.policy}}
      confirm: {title: "Restore ${metadata.name} into this cluster?", preview: true}
      onSuccess: {toast: "Restore ${input.name} was created"}
```

<details><summary><a href="../../testdata/ui-conformance/models/velero-ui/backup/completed">completed</a></summary>

```text
detailTab "Backup"
  step "Validate": done
  step "Back up": done
  step "Wait for plugins": done
  step "Finalize": done
  field "Phase": Completed (ok)
  field "Items": 100% 412 of 412
  field "Errors": 0
  field "Warnings": 0
  field "Started": 2026-12-20T02:00:00Z
  field "Took": 6m12s
  field "Expires": 2027-01-19T02:00:00Z
  field "Namespaces": [shop] [billing]
  field "Location": default
  button "Restore": dialog
  button "Download the log": external
  text: The address of the log expires in 10 minutes.
  table "Restores": Name | Phase | Started | Errors | Warnings
    rows: of velero.io.v1.restores
    button "Open": open
  when empty: Nobody restored it
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/velero-ui/backup/failed">failed</a></summary>

```text
detailTab "Backup"
  callout "Some of it could not be backed up": warn, 3 errors in its log.
  step "Validate": done
  step "Back up": done
  step "Wait for plugins": done
  step "Finalize": done
  field "Phase": PartiallyFailed (warn)
  field "Items": 100% 412 of 412
  field "Errors": 3 (error)
  field "Warnings": 1 (warn)
  field "Started": 2026-12-20T02:00:00Z
  field "Took": 6m12s
  field "Expires": 2027-01-19T02:00:00Z
  field "Namespaces": [shop] [billing]
  field "Location": default
  button "Restore": dialog
  button "Get the log": apply
  table "Restores": Name | Phase | Started | Errors | Warnings
    rows: of velero.io.v1.restores
    button "Open": open
  when empty: Nobody restored it
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/velero-ui/backup/loading">loading</a></summary>

```text
detailTab "Backup"
  step "Validate": done
  step "Back up": done
  step "Wait for plugins": done
  step "Finalize": done
  field "Phase": Completed (ok)
  field "Items": 100% 412 of 412
  field "Errors": 0
  field "Warnings": 0
  field "Started": 2026-12-20T02:00:00Z
  field "Took": 6m12s
  field "Expires": 2027-01-19T02:00:00Z
  field "Namespaces": [shop] [billing]
  field "Location": default
  button "Restore": dialog
  button "Get the log": apply, disabled, loading
  button "Download the log": external, disabled, loading
  text: loading
  table "Restores": Name | Phase | Started | Errors | Warnings
    rows: of velero.io.v1.restores
    button "Open": open
  when empty: Nobody restored it
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/velero-ui/backup/refused">refused</a></summary>

```text
detailTab "Backup"
  callout "Velero refuses this backup": error, an existing backup storage location was not specified at backup creation time and the default default was not found.
  step "Validate": failed
  step "Back up": pending
  step "Wait for plugins": pending
  step "Finalize": pending
  field "Phase": FailedValidation (error)
  field "Errors": 0
  field "Warnings": 0
  field "Started": not yet
  field "Expires": —
  field "Namespaces": [shop] [billing]
  field "Location": default
  button "Restore": dialog, disabled Only a backup that ended can be restored
  button "Get the log": apply, disabled The log is there when the backup ended
  table "Restores": Name | Phase | Started | Errors | Warnings
    rows: of velero.io.v1.restores
    button "Open": open
  when empty: Nobody restored it
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/velero-ui/backup/restore">restore</a></summary>

```text
detailTab "Backup"
  dialog "Restore nightly-20261220"
    input "Name": text, nightly-20261220-restore, required
    input "Namespaces": multiSelect, ["shop"], None chosen restores all that the backup has.
    input "Objects that exist already": select, none
    button "Restore": apply, asks Restore nightly-20261220 into this cluster?
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/velero-ui/backup/running">running</a></summary>

```text
detailTab "Backup"
  step "Validate": done
  step "Back up": current
  step "Wait for plugins": pending
  step "Finalize": pending
  field "Phase": InProgress (info)
  field "Items": 32% 130 of 412
  field "Errors": 0
  field "Warnings": 0
  field "Started": 2026-12-20T02:00:00Z
  field "Expires": 2027-01-19T02:00:00Z
  field "Namespaces": [shop] [billing]
  field "Location": default
  button "Restore": dialog, disabled Only a backup that ended can be restored
  button "Get the log": apply, disabled The log is there when the backup ended
  table "Restores": Name | Phase | Started | Errors | Warnings
    rows: of velero.io.v1.restores
    button "Open": open
  when empty: Nobody restored it
```

</details>

## velero-ui: new-backup

```yaml
# Row 33 of docs/PLUGIN_UI.md, section 12: a form in klados' create dialog.
schema: ui/1.0
slot: createForm
id: new-backup
label: Backup
gvr: velero.io.v1.backups
blocks:
  - form:
      id: backup
      inputs:
        - {id: name, label: Name, type: text, format: dns1123Subdomain, required: true}
        - {id: namespaces, label: Namespaces, type: namespacePicker, multi: true, placeholder: All namespaces, help: None chosen backs up all of them.}
        - {id: ttl, label: Keep it for, type: duration, default: "'720h'", min: 1h}
        - {id: volumes, label: Take snapshots of the volumes, type: toggle, default: "true"}
      submit:
        label: Create backup
        apply:
          object: >-
            {'apiVersion': 'velero.io/v1', 'kind': 'Backup', 'metadata': {'name': input.name, 'namespace': 'velero'},
             'spec': {'includedNamespaces': size(input.namespaces) == 0 ? ['*'] : input.namespaces, 'ttl': input.ttl, 'snapshotVolumes': input.volumes}}
```

<details><summary><a href="../../testdata/ui-conformance/models/velero-ui/new-backup/filled">filled</a></summary>

```text
createForm "Backup"
  form "backup"
    input "Name": text, Before Upgrade, required, Use at most 253 lowercase letters, digits, “-” and “.”; each part starts and ends with a letter or digit.
    input "Namespaces": namespacePicker, ["shop"], None chosen backs up all of them.
    input "Keep it for": duration, 10m, Must be at least 1h.
    input "Take snapshots of the volumes": toggle, false
    button "Create backup": apply
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/velero-ui/new-backup/open">open</a></summary>

```text
createForm "Backup"
  form "backup"
    input "Name": text, required, This field is required.
    input "Namespaces": namespacePicker, None chosen backs up all of them.
    input "Keep it for": duration, 720h
    input "Take snapshots of the volumes": toggle, true
    button "Create backup": apply
```

</details>

## velero-ui: schedule

```yaml
# Row 33 of docs/PLUGIN_UI.md, section 12: a Velero Schedule and its backups.
schema: ui/1.0
slot: detailTab
id: schedule
label: Schedule
gvr: velero.io.v1.schedules
views:
  backups:
    gvr: velero.io.v1.backups
    namespaces: "[metadata.namespace]"
    labelSelector: "{'velero.io/schedule-name': metadata.name}"
let:
  paused: "spec.?paused.orValue(false)"
blocks:
  - when: size(status.?validationErrors.orValue([])) > 0
    callout: {tone: error, title: Velero refuses this schedule, body: "${status.validationErrors.join(' ')}"}
  - fields:
      layout: inline
      items:
        - {label: State, value: {badge: "let.paused ? 'Paused' : status.?phase.orValue('New')", tone: "let.paused ? 'warn' : status.?phase.orValue('') == 'Enabled' ? 'ok' : 'neutral'"}}
        - {label: Schedule, value: {text: spec.schedule, mono: true}}
        - {label: Last backup, value: {time: "status.?lastBackup.orValue('')", empty: none yet}}
        - {label: Kept for, value: {duration: "spec.template.?ttl.orValue('720h')"}}
  - actions:
      - {id: pause, label: Pause, icon: pause, when: "!let.paused", patch: {body: "{'spec': {'paused': true}}", undo: {body: "{'spec': {'paused': false}}"}}}
      - {id: resume, label: Resume, icon: play, intent: primary, when: let.paused, patch: {body: "{'spec': {'paused': false}}"}}
  - table:
      title: "Backups (${total})"
      view: backups
      defaultSort: {column: started, desc: true}
      empty: It made no backup yet
      columns:
        - {label: Name, value: metadata.name}
        - {label: Phase, value: {badge: "self.?status.?phase.orValue('New')"}}
        - {label: Started, value: {time: "self.?status.?startTimestamp.orValue('')"}}
        - {label: Errors, value: {number: "self.?status.?errors.orValue(0)"}}
```

<details><summary><a href="../../testdata/ui-conformance/models/velero-ui/schedule/enabled">enabled</a></summary>

```text
detailTab "Schedule"
  field "State": Enabled (ok)
  field "Schedule": 0 2 * * *
  field "Last backup": 2026-12-20T02:00:00Z
  field "Kept for": 30d
  button "Pause": patch
  table: Name | Phase | Started | Errors
    rows: of velero.io.v1.backups
    button "Open": open
  when empty: It made no backup yet
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/velero-ui/schedule/paused">paused</a></summary>

```text
detailTab "Schedule"
  read-only: Read-only mode is on for prod
  field "State": Paused (warn)
  field "Schedule": 0 2 * * *
  field "Last backup": none yet
  field "Kept for": 30d
  button "Resume": patch, disabled Read-only mode is on for prod
  table: Name | Phase | Started | Errors
    rows: of velero.io.v1.backups
    button "Open": open
  when empty: It made no backup yet
```

</details>

## words-ui: words

```yaml
# A tab whose words are messages (11.3): the user reads them in their language, or in
# English.
schema: ui/1.1
slot: detailTab
id: words
label: $t:tab.title
gvr: core.v1.pods
blocks:
  - callout:
      tone: info
      title: $t:callout.title
      body: "${t('callout.body', {'pod': metadata.name, 'node': spec.nodeName})}"
  - fields:
      items:
        - {label: "$t:phase", value: {badge: "t('phase.' + status.phase, null)", tone: toneOf(status.phase)}}
        - {label: "$t:containers", value: "t('containers.of', [size(spec.containers), metadata.namespace])"}
        - {label: "$t:limit", value: {quantity: spec.none, empty: "$t:none"}}
  - table:
      title: "${t('containers')} (${total})"
      rows: spec.containers
      columns:
        - {label: "$t:name", value: row.name}
        - {label: "$t:image", value: row.image}
      rowActions: [{id: copy, label: "${t('copy', row.name)}", copy: row.image}]
      empty: $t:none
  - actions:
      - id: restart
        label: $t:restart
        delete: {}
        confirm: {title: "${t('restart.title', metadata.name)}", body: $t:restart.body, confirmLabel: $t:restart}
```

<details><summary><a href="../../testdata/ui-conformance/models/words-ui/words/arabic">arabic</a></summary>

```text
detailTab "كلمات"
  callout "هذا البود بلغتك": info, يعمل web-7d9f8 على worker-a.
  field "المرحلة": قيد التشغيل (ok)
  field "الحاويات": 2 في shop
  field "الحد": لا شيء
  table "الحاويات (٢)": الاسم | الصورة
    row: web | ghcr.io/example/web:1.4.2
      button "نسخ صورة web": copy
    row: sidecar | ghcr.io/example/proxy@sha256:4f2c9e1a
      button "نسخ صورة sidecar": copy
  button "إعادة التشغيل": delete, asks إعادة تشغيل web-7d9f8؟
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/words-ui/words/english">english</a></summary>

```text
detailTab "Words"
  callout "This pod in your language": info, web-7d9f8 runs on worker-a.
  field "Phase": Running (ok)
  field "Containers": 2 in shop
  field "Limit": None
  table "Containers (2)": Name | Image
    row: web | ghcr.io/example/web:1.4.2
      button "Copy the image of web": copy
    row: sidecar | ghcr.io/example/proxy@sha256:4f2c9e1a
      button "Copy the image of sidecar": copy
  button "Restart": delete, asks Restart web-7d9f8?
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/words-ui/words/latvian">latvian</a></summary>

```text
detailTab "Vārdi"
  callout "Šis pods tavā valodā": info, web-7d9f8 darbojas uz worker-a.
  field "Fāze": Darbojas (ok)
  field "Konteineri": 2, nosaukumvieta shop
  field "Ierobežojums": Nav
  table "Konteineri (2)": Nosaukums | Attēls
    row: web | ghcr.io/example/web:1.4.2
      button "Kopēt web attēlu": copy
    row: sidecar | ghcr.io/example/proxy@sha256:4f2c9e1a
      button "Kopēt sidecar attēlu": copy
  button "Pārstartēt": delete, asks Vai pārstartēt web-7d9f8?
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/words-ui/words/no-french">no-french</a></summary>

```text
detailTab "Words"
  callout "This pod in your language": info, web-7d9f8 runs on worker-a.
  field "Phase": Running (ok)
  field "Containers": 2 in shop
  field "Limit": None
  table "Containers (2)": Name | Image
    row: web | ghcr.io/example/web:1.4.2
      button "Copy the image of web": copy
    row: sidecar | ghcr.io/example/proxy@sha256:4f2c9e1a
      button "Copy the image of sidecar": copy
  button "Restart": delete, asks Restart web-7d9f8?
```

</details>

## klados' own panels

The tabs of klados that are templates, too (`internal/plugin/ui/builtin`).

### binding

[binding.yaml](../../internal/plugin/ui/builtin/binding.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/binding/cluster">cluster</a></summary>

```text
detailTab "Binding"
  field "Role Reference": ClusterRole/cluster-admin
  section "Subjects"
    table: Kind | Name | Namespace
      row: Group | system:masters | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/binding/cluster-role-in-namespace">cluster-role-in-namespace</a></summary>

```text
detailTab "Binding"
  field "Role Reference": ClusterRole/view
  section "Subjects"
    table: Kind | Name | Namespace
      row: ServiceAccount | ci | build
      row: User | jane@example.com {Kind User is not served by this cluster} | —
      row: Group | system:serviceaccounts:build {Kind Group is not served by this cluster} | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/binding/full">full</a></summary>

```text
detailTab "Binding"
  field "Role Reference": Role/deployer
  section "Subjects"
    table: Kind | Name | Namespace
      row: ServiceAccount | ci | build
      row: User | jane@example.com | —
      row: Group | system:serviceaccounts:build | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/binding/none">none</a></summary>

```text
detailTab "Binding"
  section "Subjects"
    table: Kind | Name | Namespace
    empty: No subjects
```

</details>

### cluster

[cluster.yaml](../../internal/plugin/ui/builtin/cluster.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/cluster/forbidden-nodes">forbidden-nodes</a></summary>

```text
page "dev"
  section "Needs attention"
    field "Warnings in the last hour": 0
      button "Warnings": navigate
  section "Workloads"
    field "Pods": 3, 3 running
      button "Pods": navigate
    field "Deployments": 2, 2 ready
      button "Deployments": navigate
    field "StatefulSets": 7, 7 ready
      button "StatefulSets": navigate
    field "DaemonSets": 4, 4 ready
      button "DaemonSets": navigate
    field "Jobs": (unavailable: The cluster does not serve this kind)
      button "Jobs": navigate
    field "Volume claims": 0, 0 bound
      button "Volume claims": navigate
  section "Pods by state"
    table: State | Pods
      row: Running (ok) | 3
        button "Pods": navigate
  section "Warnings of the last hour"
    table: Reason | Events
    empty: No warnings
  section "Nodes"
    text: You are not permitted to list the nodes of this cluster, so what they have and how they are is not here.
    field "Nodes": (unavailable: You are not permitted to list these)
      button "Nodes": navigate
    field "Ready": (unavailable: You are not permitted to list these)
      button "Nodes that are ready": navigate
  section "Capacity": What all pods of the cluster ask for, of what the nodes have for them
    field "CPU requests": (unavailable: You are not permitted to list these)
    field "CPU limits": (unavailable: You are not permitted to list these)
    field "Pods": (unavailable: You are not permitted to list these)
    field "Memory requests": (unavailable: You are not permitted to list these)
    field "Memory limits": (unavailable: You are not permitted to list these)
  text: klados found no Prometheus in this cluster, so what its pods and nodes use is not here. The settings of the cluster take the address of one.
  section "Control plane"
    field "Kubernetes": v1.31.2
    field "Kubelets": (unavailable: You are not permitted to list these)
    field "/livez": unknown (warn)
    field "/readyz": unknown (warn)
    field "/healthz": unknown (warn)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/cluster/full">full</a></summary>

```text
page "prod"
  callout "The API server says that it is not well": error, Its /readyz check fails. The log of the kube-apiserver names what fails; the state of its control plane is below.
  callout "7 Helm releases failed": error, api, ingress, queue, shop, web and others
    button "Show them": navigate
  section "Needs attention"
    field "Nodes not ready": 1, error
      button "Nodes that are not ready": navigate
    field "Pods with a problem": 10, error
      button "Pods with a problem": navigate
    field "Deployments with a problem": 3, 1 stalled rollout, error
      button "Deployments with a problem": navigate
    field "Jobs that failed": 1, warn
      button "Jobs that failed": navigate
    field "Volume claims not bound": 1, warn
      button "Volume claims that are not bound": navigate
    field "Warnings in the last hour": 21, warn
      button "Warnings": navigate
  section "Workloads"
    field "Pods": 1,234, 1,200 running
      button "Pods": navigate
    field "Deployments": 58, 55 ready
      button "Deployments": navigate
    field "StatefulSets": 7, 7 ready
      button "StatefulSets": navigate
    field "DaemonSets": 4, 4 ready
      button "DaemonSets": navigate
    field "Jobs": 12, 2 running
      button "Jobs": navigate
    field "Volume claims": 9, 8 bound
      button "Volume claims": navigate
  section "Pods by state"
    table: State | Pods
      row: Running (ok) | 1,200
        button "Pods": navigate
      row: Completed (ok) | 20
        button "Pods": navigate
      row: CrashLoopBackOff (error) | 8
        button "Pods": navigate
      row: Pending (info) | 3
        button "Pods": navigate
      row: Init:Error (error) | 2
        button "Pods": navigate
      row: Init:0/2 | 1
        button "Pods": navigate
  section "Warnings of the last hour"
    table: Reason | Events
      row: BackOff | 18
        button "Events": navigate
      row: FailedMount | 3
        button "Events": navigate
  section "Nodes"
    field "Nodes": 6
      button "Nodes": navigate
    field "Ready": 5, warn
      button "Nodes that are ready": navigate
    field "Cordoned": 1, warn
      button "Nodes that take no pods": navigate
    table "Busiest nodes": Node | CPU | Memory
      row: worker-1 | 91% 91% | 62% 62%
      row: worker-2 | 40% 40% | —
  section "Capacity": What all pods of the cluster ask for, of what the nodes have for them
    field "CPU used": 27% 12.75 / 48 cores
    field "CPU requests": 51% 24.5 / 48 cores
    field "CPU limits": 100% 70.25 / 48 cores
    field "Pods": 100% 1,234 of 660 (error)
    field "Memory used": 42% 80 / 192 GiB
    field "Memory requests": 52% 100 / 192 GiB
    field "Memory limits": 100% 200 / 192 GiB
  section "Use over time"
    form "over"
      input "Namespace": namespacePicker, Its busiest pods; without one, the busiest namespaces.
    chart: stackedArea, cpu, 1h
      series "CPU by namespace shop": 3 points
      series "CPU by namespace monitoring": 3 points
    chart: stackedArea, bytes, 1h
      series "Memory by namespace": 3 points
  section "Control plane"
    field "Kubernetes": v1.31.2
    field "Kubelets": [v1.30.8 (1)] [v1.31.2 (5)]
    field "/livez": healthy (ok)
    field "/readyz": degraded (warn)
    field "/healthz": healthy (ok)
    table "Component statuses": Component | Status | Message
      row: etcd-0 | healthy (ok) | ok
      row: scheduler | degraded (warn) | connection refused
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/cluster/loading">loading</a></summary>

```text
page "dev"
  group: loading
  section "Needs attention"
    field "Nodes not ready": (loading), error
      button "Nodes that are not ready": navigate
    field "Pods with a problem": (loading), error
      button "Pods with a problem": navigate, disabled, loading
    field "Deployments with a problem": (loading)
      button "Deployments with a problem": navigate
    field "StatefulSets not ready": (loading), warn
      button "StatefulSets that are not ready": navigate
    field "DaemonSets not ready": (loading), warn
      button "DaemonSets that are not ready": navigate
    field "Jobs that failed": (loading), warn
      button "Jobs that failed": navigate
    field "Volume claims not bound": (loading), warn
      button "Volume claims that are not bound": navigate
    field "Warnings in the last hour": (loading)
      button "Warnings": navigate
  section "Workloads"
    field "Pods": (loading)
      button "Pods": navigate
    field "Deployments": (loading)
      button "Deployments": navigate
    field "StatefulSets": (loading)
      button "StatefulSets": navigate
    field "DaemonSets": (loading)
      button "DaemonSets": navigate
    field "Jobs": (loading)
      button "Jobs": navigate
    field "Volume claims": (loading)
      button "Volume claims": navigate
  section "Pods by state"
    table: loading
  section "Warnings of the last hour"
    table: loading
  section "Nodes"
    text: loading
    field "Nodes": (loading)
      button "Nodes": navigate
    field "Ready": (loading)
      button "Nodes that are ready": navigate
    field "Cordoned": (loading), warn
      button "Nodes that take no pods": navigate
  section "Capacity": What all pods of the cluster ask for, of what the nodes have for them
    field "CPU requests": (loading)
    field "CPU limits": (loading)
    field "Pods": (loading)
    field "Memory requests": (loading)
    field "Memory limits": (loading)
  text: klados found no Prometheus in this cluster, so what its pods and nodes use is not here. The settings of the cluster take the address of one.
  section "Control plane"
    field "Kubernetes": v1.31.2
    field "Kubelets": (loading)
    field "/livez": unknown (warn)
    field "/readyz": unknown (warn)
    field "/healthz": unknown (warn)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/cluster/namespace">namespace</a></summary>

```text
page "prod"
  callout "1 Helm release failed": error, web
    button "Show them": navigate
  section "Needs attention"
    field "Warnings in the last hour": 0
      button "Warnings": navigate
  section "Workloads"
    field "Pods": 3, 3 running
      button "Pods": navigate
    field "Deployments": 2, 2 ready
      button "Deployments": navigate
    field "StatefulSets": 7, 7 ready
      button "StatefulSets": navigate
    field "DaemonSets": 4, 4 ready
      button "DaemonSets": navigate
    field "Jobs": 0, 0 running
      button "Jobs": navigate
    field "Volume claims": 0, 0 bound
      button "Volume claims": navigate
  section "Pods by state"
    table: State | Pods
      row: Running (ok) | 3
        button "Pods": navigate
  section "Warnings of the last hour"
    table: Reason | Events
    empty: No warnings
  section "Nodes"
    field "Nodes": 1
      button "Nodes": navigate
    field "Ready": 1, ok
      button "Nodes that are ready": navigate
  section "Capacity": What all pods of the cluster ask for, of what the nodes have for them
    field "CPU requests": 100% 24.5 / 3.92 cores (error)
    field "CPU limits": 100% 70.25 / 3.92 cores
    field "Pods": 100% 1,234 of 110 (error)
    field "Memory requests": 100% 100 / 8 GiB (error)
    field "Memory limits": 100% 200 / 8 GiB
  section "Use over time"
    form "over"
      input "Namespace": namespacePicker, shop, Its busiest pods; without one, the busiest namespaces.
    chart: line, cpu, 1h
      series "CPU by pod": 0 points, loading
    chart: line, bytes, 1h
      series "Memory by pod": 0 points, loading
  section "Control plane"
    field "Kubernetes": v1.31.2
    field "Kubelets": [v1.31.2 (1)]
    field "/livez": unknown (warn)
    field "/readyz": unknown (warn)
    field "/healthz": unknown (warn)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/cluster/well">well</a></summary>

```text
page "dev"
  section "Needs attention"
    field "Warnings in the last hour": 0
      button "Warnings": navigate
  section "Workloads"
    field "Pods": 3, 3 running
      button "Pods": navigate
    field "Deployments": 2, 2 ready
      button "Deployments": navigate
    field "StatefulSets": 7, 7 ready
      button "StatefulSets": navigate
    field "DaemonSets": 4, 4 ready
      button "DaemonSets": navigate
    field "Jobs": 0, 0 running
      button "Jobs": navigate
    field "Volume claims": 0, 0 bound
      button "Volume claims": navigate
  section "Pods by state"
    table: State | Pods
      row: Running (ok) | 3
        button "Pods": navigate
  section "Warnings of the last hour"
    table: Reason | Events
    empty: No warnings
  section "Nodes"
    field "Nodes": 1
      button "Nodes": navigate
    field "Ready": 1, ok
      button "Nodes that are ready": navigate
  section "Capacity": What all pods of the cluster ask for, of what the nodes have for them
    field "CPU requests": 100% 24.5 / 3.92 cores (error)
    field "CPU limits": 100% 70.25 / 3.92 cores
    field "Pods": 100% 1,234 of 110 (error)
    field "Memory requests": 100% 100 / 8 GiB (error)
    field "Memory limits": 100% 200 / 8 GiB
  text: klados found no Prometheus in this cluster, so what its pods and nodes use is not here. The settings of the cluster take the address of one.
  section "Control plane"
    field "Kubernetes": v1.31.2
    field "Kubelets": [v1.31.2 (1)]
    field "/livez": healthy (ok)
    field "/readyz": healthy (ok)
    field "/healthz": healthy (ok)
```

</details>

### conditions

[conditions.yaml](../../internal/plugin/ui/builtin/conditions.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/conditions/full">full</a></summary>

```text
detailTab "Conditions"
  condition "Ready": True, AllGood, every part is in place, 2026-12-19T09:00:00Z
  condition "Synced": False, ApplyFailed, part 7 was refused by the admission webhook: the label owner is missing, 2026-12-19T09:00:00Z
  condition "Stalled": Unknown, 2026-12-19T09:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/conditions/no-status">no-status</a></summary>

```text
detailTab "Conditions"
  text: No conditions reported on this resource.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/conditions/none">none</a></summary>

```text
detailTab "Conditions"
  text: No conditions reported on this resource.
```

</details>

### configmap

[configmap.yaml](../../internal/plugin/ui/builtin/configmap.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/configmap/empty">empty</a></summary>

```text
detailTab "Data"
  text: No data
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/configmap/full">full</a></summary>

```text
detailTab "Data"
  section "Data (6 keys)"
    code "app.yaml": yaml
      | replicas: 3
      | logLevel: info
      | features:
      |   search: true
    code "empty": text
    code "greeting": text
      | hello world
    code "server.toml": toml
      | [server]
      | port = 8080
    code "settings.json": json
      | {"theme": "dark", "beta": false}
    code "start.sh": shell
      | #!/bin/sh
      | set -e
      | exec /app --port "$PORT"
  section "Binary Data (2 keys)"
    section "favicon.ico (binary)": collapsed
      code "favicon.ico": text
    section "logo.png (binary)": collapsed
      code "logo.png": text
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/configmap/more-lines">more-lines</a></summary>

```text
detailTab "Data"
  section "Data (1 key)"
    code "app.yaml": yaml
      | key0: 0
      | key1: 1
      | key2: 2
      | key3: 3
      | key4: 4
      | key5: 5
      | key6: 6
      | key7: 7
      | key8: 8
      | key9: 9
      | key10: 10
      | key11: 11
      | key12: 12
      | key13: 13
      | key14: 14
      | key15: 15
      | key16: 16
      | key17: 17
      | key18: 18
      | key19: 19
      | key20: 20
      | key21: 21
      | key22: 22
      | key23: 23
      | key24: 24
      | key25: 25
      | key26: 26
      | key27: 27
      | key28: 28
      | key29: 29
      | key30: 30
      | key31: 31
      | key32: 32
      | key33: 33
      | key34: 34
      | key35: 35
      | key36: 36
      | key37: 37
      | key38: 38
      | key39: 39
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/configmap/one-key">one-key</a></summary>

```text
detailTab "Data"
  section "Data (1 key)"
    code "greeting": text
      | hello world
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/configmap/only-binary">only-binary</a></summary>

```text
detailTab "Data"
  section "Binary Data (1 key)"
    section "favicon.ico (binary)": collapsed
      code "favicon.ico": text
```

</details>

### crd

[crd.yaml](../../internal/plugin/ui/builtin/crd.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/crd/full">full</a></summary>

```text
detailTab "CRD"
  button "View Instances": navigate
  table "Versions": Name | Served | Storage | Deprecated
    row: v1 | True (ok) | False | —
    row: v1beta1 | True (ok) | True (ok) | —
    row: v1alpha1 | False (error) | False | True (warn) {example.com/v1alpha1 Widget is deprecated; use example.com/v1}
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/crd/no-spec">no-spec</a></summary>

```text
detailTab "CRD"
  table "Versions": Name | Served | Storage | Deprecated
  empty: No versions
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/crd/not-served">not-served</a></summary>

```text
detailTab "CRD"
  table "Versions": Name | Served | Storage | Deprecated
    row: v1 | False (error) | True (ok) | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/crd/stored-not-served">stored-not-served</a></summary>

```text
detailTab "CRD"
  button "View Instances": navigate
  table "Versions": Name | Served | Storage | Deprecated
    row: v1alpha1 | False (error) | True (ok) | —
    row: v1 | True (ok) | False | —
    row: v2 | True (ok) | False | —
```

</details>

### crd-schema

[crd-schema.yaml](../../internal/plugin/ui/builtin/crd-schema.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/crd-schema/full">full</a></summary>

```text
detailTab "Schema"
  form "view"
    input "Version": select, v1, required
    input "Find a field": text, Its name, or the end of its path: template.spec
  node "apiVersion": string, APIVersion defines the versioned schema of this representation of an object.
  node "kind": string
  node "metadata": object
  node "spec": object, required, What the widget is to be like.
    node "byZone": map[string][]object
    node "colour": string, required, Default: red
One of: red, green, blue
The colour of its paint.
    node "config": object with any fields or null
    node "containers": []object, What it runs.
    node "labels": map[string]string
    node "parent": Widget
    node "port": integer or string
    node "replicas": integer (int32), Default: 1
  node "status": object
    node "ready": boolean
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/crd-schema/no-schema">no-schema</a></summary>

```text
detailTab "Schema"
  form "view"
    input "Version": select, v1, required
    input "Find a field": text, Its name, or the end of its path: template.spec
  text: This version has no schema of its fields
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/crd-schema/none-served">none-served</a></summary>

```text
detailTab "Schema"
  form "view"
    input "Version": select, required, This field is required.
    input "Find a field": text, Its name, or the end of its path: template.spec
  text: No version is served
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/crd-schema/opened">opened</a></summary>

```text
detailTab "Schema"
  form "view"
    input "Version": select, v1, required
    input "Find a field": text, Its name, or the end of its path: template.spec
  node "apiVersion": string, APIVersion defines the versioned schema of this representation of an object.
  node "kind": string
  node "metadata": object
  node "spec": object, required, What the widget is to be like.
    node "byZone": map[string][]object
      node "weight": integer
    node "colour": string, required, Default: red
One of: red, green, blue
The colour of its paint.
    node "config": object with any fields or null
    node "containers": []object, What it runs.
      node "name": string, required
      node "ports": []object
    node "labels": map[string]string
    node "parent": Widget
    node "port": integer or string
    node "replicas": integer (int32), Default: 1
  node "status": object
    node "ready": boolean
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/crd-schema/other-version">other-version</a></summary>

```text
detailTab "Schema"
  form "view"
    input "Version": select, v1beta1, required
    input "Find a field": text, Its name, or the end of its path: template.spec
  node "spec": object
    node "color": string
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/crd-schema/search">search</a></summary>

```text
detailTab "Schema"
  form "view"
    input "Version": select, v1, required
    input "Find a field": text, Ports.port, Its name, or the end of its path: template.spec
  node "spec": object, required, What the widget is to be like.
    node "containers": []object, What it runs.
      node "ports": []object
        node "port": integer
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/crd-schema/search-nothing">search-nothing</a></summary>

```text
detailTab "Schema"
  form "view"
    input "Version": select, v1, required
    input "Find a field": text, nothing, Its name, or the end of its path: template.spec
  empty: No field has this in its name
```

</details>

### csi-capabilities

[csi-capabilities.yaml](../../internal/plugin/ui/builtin/csi-capabilities.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/csi-capabilities/defaults">defaults</a></summary>

```text
detailTab "Capabilities"
  field "Attach Required": Yes
  field "Pod Info On Mount": No
  field "Storage Capacity": No
  field "FS Group Policy": ReadWriteOnceWithFSType
  field "Volume Lifecycle Modes": Persistent
  field "Snapshot Classes": None for this driver
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/csi-capabilities/forbidden">forbidden</a></summary>

```text
detailTab "Capabilities"
  field "Attach Required": No
  field "Pod Info On Mount": Yes
  field "Storage Capacity": Yes
  field "FS Group Policy": File
  field "Volume Lifecycle Modes": Persistent, Ephemeral
  field "Snapshot Classes": (error: data source classes failed: Not permitted: list on snapshot.storage.k8s.io.v1.volumesnapshotclasses)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/csi-capabilities/full">full</a></summary>

```text
detailTab "Capabilities"
  field "Attach Required": No
  field "Pod Info On Mount": Yes
  field "Storage Capacity": Yes
  field "FS Group Policy": File
  field "Volume Lifecycle Modes": Persistent, Ephemeral
  field "Snapshot Classes": [daily] [weekly]
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/csi-capabilities/loading">loading</a></summary>

```text
detailTab "Capabilities"
  field "Attach Required": No
  field "Pod Info On Mount": Yes
  field "Storage Capacity": Yes
  field "FS Group Policy": File
  field "Volume Lifecycle Modes": Persistent, Ephemeral
  field "Snapshot Classes": (loading)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/csi-capabilities/no-snapshots">no-snapshots</a></summary>

```text
detailTab "Capabilities"
  field "Attach Required": No
  field "Pod Info On Mount": Yes
  field "Storage Capacity": Yes
  field "FS Group Policy": File
  field "Volume Lifecycle Modes": Persistent, Ephemeral
  field "Snapshot Classes": This cluster has none: it does not serve VolumeSnapshotClass
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/csi-capabilities/not-all">not-all</a></summary>

```text
detailTab "Capabilities"
  field "Attach Required": No
  field "Pod Info On Mount": Yes
  field "Storage Capacity": Yes
  field "FS Group Policy": File
  field "Volume Lifecycle Modes": Persistent, Ephemeral
  field "Snapshot Classes": None found, but not all could be read
  note: Only 20000 of the 35000 volumesnapshotclasses were searched.
```

</details>

### deployment-detail

[deployment-detail.yaml](../../internal/plugin/ui/builtin/deployment-detail.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/deployment-detail/full">full</a></summary>

```text
detailTab "Details"
  section "Replicas"
    field "Desired": 4
    field "Ready": 3
    field "Available": 3
    field "Updated": 2
  section "Update Strategy"
    field "Type": RollingUpdate
    field "Max Surge": 25%
    field "Max Unavailable": 0
  field "Selector": [app=web] [tier=frontend] [track notin (canary)]
  section "Conditions"
    condition "Available": True, MinimumReplicasAvailable, Deployment has minimum availability., 2026-12-19T09:00:00Z
    condition "Progressing": True, ReplicaSetUpdated, ReplicaSet "web-7d4b9c6f5d" is progressing., 2026-12-19T09:00:00Z
    condition "ReplicaFailure": True, FailedCreate, pods "web-7d4b9c6f5d-" is forbidden: exceeded quota: compute, requested: limits.memory=2Gi, used: limits.memory=7Gi, limited: limits.memory=8Gi, 2026-12-19T09:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/deployment-detail/no-spec">no-spec</a></summary>

```text
detailTab "Details"
  section "Replicas"
    field "Desired": 1
    field "Ready": 0
    field "Available": 0
    field "Updated": 0
  section "Update Strategy"
    field "Type": —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/deployment-detail/recreate">recreate</a></summary>

```text
detailTab "Details"
  section "Replicas"
    field "Desired": 0
    field "Ready": 0
    field "Available": 0
    field "Updated": 0
  section "Update Strategy"
    field "Type": Recreate
  field "Selector": [app=web] [tier=frontend]
```

</details>

### drain

[drain.yaml](../../internal/plugin/ui/builtin/drain.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/drain/drained">drained</a></summary>

```text
detailTab "Drain"
  callout "Drained": ok, Every pod to evict left the node (8). The node stays cordoned.
  section "Drain this node"
    text: Lets no new pods onto the node, and evicts 0 pods. Pods of DaemonSets stay, and disruption budgets are kept. It gives up after 5 minutes.
    form "options"
      input "Leave pods with emptyDir data on the node": toggle, false
      button "Drain worker-1": command, asks Drain worker-1?
  code "Log": log
    | node/node-1 cordoned
    | evicting pod shop/web-1
    | pod/web-1 evicted
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/drain/empty-dir">empty-dir</a></summary>

```text
detailTab "Drain"
  section "Drain this node"
    text: Lets no new pods onto the node, and evicts 12 pods. Pods of DaemonSets stay, and disruption budgets are kept. It gives up after 5 minutes.
    callout "2 pods have data in emptyDir volumes": warn, An eviction deletes this data for good.
    table "Pods with emptyDir data": Pod | Namespace
      row: db-0 | shop
      row: cache-1 | shop
    form "options"
      input "Leave pods with emptyDir data on the node": toggle, false
      button "Drain worker-1": command, asks Drain worker-1?
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/drain/idle">idle</a></summary>

```text
detailTab "Drain"
  section "Drain this node"
    text: Lets no new pods onto the node, and evicts 12 pods. Pods of DaemonSets stay, and disruption budgets are kept. It gives up after 5 minutes.
    form "options"
      input "Leave pods with emptyDir data on the node": toggle, false
      button "Drain worker-1": command, asks Drain worker-1?
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/drain/loading">loading</a></summary>

```text
detailTab "Drain"
  card: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/drain/not-known">not-known</a></summary>

```text
detailTab "Drain"
  section "Drain this node"
    callout "Its pods are not known": warn, the cluster does not let you read the list of its pods
    form "options"
      input "Leave pods with emptyDir data on the node": toggle, false
      button "Drain worker-1": command, asks Drain worker-1?
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/drain/pods-left">pods-left</a></summary>

```text
detailTab "Drain"
  callout "The drain failed": error, The pods did not leave within 5m0s. The node stays cordoned.
  table "Pods left (2)": Pod | Namespace | Why
    row: db-0 | shop | Not evicted: the disruption budget db needs 1 healthy pod and has 1 currently
    row: cache-1 | shop | Evicted, but still on the node
  section "Drain this node"
    text: Lets no new pods onto the node, and evicts 2 pods. Pods of DaemonSets stay, and disruption budgets are kept. It gives up after 5 minutes.
    callout "2 pods have data in emptyDir volumes": warn, An eviction deletes this data for good.
    table "Pods with emptyDir data": Pod | Namespace
      row: db-0 | shop
      row: cache-1 | shop
    form "options"
      input "Leave pods with emptyDir data on the node": toggle, false
      button "Drain worker-1": command, asks Drain worker-1?
  code "Log": log
    | node/node-1 cordoned
    | ERROR: the pods did not leave
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/drain/refuses">refuses</a></summary>

```text
detailTab "Drain"
  section "Drain this node"
    callout "The drain would stop before it evicts a pod": warn, Klados leaves the pods below alone. Delete those that you do not need, then drain the node.
    table "Pods that stop it (1)": Pod | Namespace | Why
      row: debug | shop | It has no controller: nothing would start it again on another node.
    form "options"
      input "Leave pods with emptyDir data on the node": toggle, false
      button "Drain worker-1": command, asks Drain worker-1?
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/drain/running">running</a></summary>

```text
detailTab "Drain"
  card "Draining worker-1"
    field "Pods gone": 38% 3 of 8
    field "Pods with emptyDir data": stay on the node
    button "Cancel drain": command
  table "Not evicted yet (1)": Pod | Namespace | Why
    row: db-0 | shop | Not evicted: Cannot evict pod as it would violate the pod's disruption budget. The disruption budget db needs 1 healthy pods and has 1 currently
  code "Log": log
    | node/node-1 cordoned
    | evicting pod shop/web-1
    | pod/web-1 evicted
  text: 40 older lines are not shown
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/drain/starting">starting</a></summary>

```text
detailTab "Drain"
  card "Draining worker-1"
    button "Cancel drain": command
  code "Log": log
    | node/node-1 cordoned
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/drain/stopped">stopped</a></summary>

```text
detailTab "Drain"
  read-only: Read-only mode is on for prod
  callout "The drain stopped: read-only": warn, Cluster prod is read-only: draining is refused. The node stays cordoned.
  section "Drain this node"
    text: Lets no new pods onto the node, and evicts 2 pods. Pods of DaemonSets stay, and disruption budgets are kept. It gives up after 5 minutes.
    form "options"
      input "Leave pods with emptyDir data on the node": toggle, false, disabled Read-only mode is on for prod
      button "Drain worker-1": command, disabled Read-only mode is on for prod, asks Drain worker-1?
```

</details>

### endpointslice

[endpointslice.yaml](../../internal/plugin/ui/builtin/endpointslice.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/endpointslice/empty">empty</a></summary>

```text
detailTab "Addresses"
  field "Address Type": —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/endpointslice/full">full</a></summary>

```text
detailTab "Addresses"
  field "Address Type": IPv4
  table "Ports": Name | Port | Protocol
    row: http | 8080 | TCP
    row: — | 9090 | UDP
  table "Addresses": Address | Node | Ready | Serving | Terminating | Target Ref
    row: 10.0.1.12 | worker-1 | True (ok) | True (ok) | False | web-7d4b9c6f5d-x2x9q
    row: 10.0.2.31 | worker-2 | False (error) | True (ok) | True (warn) | web-7d4b9c6f5d-p8k4z
    row: 10.0.3.7, 10.0.3.8 | — | True (ok) | True (ok) | False | Node/worker-3
    row: 10.0.4.9 | — | False (error) | False (error) | False | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/endpointslice/ipv6">ipv6</a></summary>

```text
detailTab "Addresses"
  field "Address Type": IPv6
  table "Ports": Name | Port | Protocol
    row: — | — | —
  table "Addresses": Address | Node | Ready | Serving | Terminating | Target Ref
    row: 2001:db8:85a3:8d3:1319:8a2e:370:7348 | ip-10-0-12-34.eu-west-1.compute.internal | True (ok) | True (ok) | False | web-7d4b9c6f5d-x2x9q
    row: — | — | True (ok) | True (ok) | False | —
```

</details>

### helm-history

[helm-history.yaml](../../internal/plugin/ui/builtin/helm-history.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/compare">compare</a></summary>

```text
detailTab "History"
  dialog "Revision 4 of web, compared"
    form "with"
      input "With revision": select, 2, required
      input "What": select, manifest, required
    diff: Revision 2 → Revision 4
      before
        | # Source: web/templates/secret.yaml
        | apiVersion: v1
        | data:
        |   password: •••••••• 77ac3e
        | kind: Secret
        | metadata:
        |   name: web
        | ---
        | # Source: web/templates/config.yaml
        | apiVersion: v1
        | kind: ConfigMap
        | metadata:
        |   name: web
        | data:
        |   tier: back
      after
        | # Source: web/templates/secret.yaml
        | apiVersion: v1
        | data:
        |   password: •••••••• 9b1f04
        | kind: Secret
        | metadata:
        |   name: web
        | ---
        | # Source: web/templates/config.yaml
        | apiVersion: v1
        | kind: ConfigMap
        | metadata:
        |   name: web
        | data:
        |   tier: front
    text: Values and what Secrets hold are hidden. The mark behind the dots differs where the value does.
    button "Show them": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/compare-same">compare-same</a></summary>

```text
detailTab "History"
  dialog "Revision 4 of web, compared"
    form "with"
      input "With revision": select, 3, required
      input "What": select, manifest, required
    text: There is no difference
    text: Values and what Secrets hold are hidden. The mark behind the dots differs where the value does.
    button "Show them": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/compare-shown">compare-shown</a></summary>

```text
detailTab "History"
  dialog "Revision 4 of web, compared with 3"
    diff: Revision 3 → Revision 4
      before
        | dsn: pg://a
      after
        | dsn: pg://b
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/compare-values">compare-values</a></summary>

```text
detailTab "History"
  dialog "Revision 4 of web, compared"
    form "with"
      input "With revision": select, 3, required
      input "What": select, values, required
    diff: Revision 3 → Revision 4
      before
        | db:
        |   dsn: •••••••• c2b790
        | replicas: •••••••• 4fd210
      after
        | db:
        |   dsn: •••••••• 0e51aa
        |   tls: true
        | replicas: •••••••• 4fd210
    text: Values and what Secrets hold are hidden. The mark behind the dots differs where the value does.
    button "Show them": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/damaged">damaged</a></summary>

```text
detailTab "History"
  table "Revisions that cannot be read": Revision | Secret | Why
    row: 5 | sh.helm.release.v1.web.v5 | gzip: invalid header
  table: Revision | Status | Chart | App version | Updated | Description
    row: 4 | Deployed (ok) | web 1.4.0 | 2.1 | 2026-01-02T03:00:00Z | Upgrade complete
      button "Compare 4 with…": dialog
    row: 3 | Failed (error) | web 1.3.0 | 2.1 | 2026-01-01T03:00:00Z | Upgrade "web" failed: timed out waiting for the condition
      button "Compare 3 with…": dialog
      button "Roll back to 3…": dialog
    row: 2 | Superseded | web 1.2.0 | 2.1 | 2026-01-01T03:00:00Z | Upgrade complete
      button "Compare 2 with…": dialog
      button "Roll back to 2…": dialog
    row: 1 | Superseded | web 1.0.0 | 2.1 | 2026-01-01T03:00:00Z | Install complete
      button "Compare 1 with…": dialog
      button "Roll back to 1…": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/loading">loading</a></summary>

```text
detailTab "History"
  table: loading
  table: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/no-permission">no-permission</a></summary>

```text
detailTab "History"
  table: Revision | Status | Chart | App version | Updated | Description
    row: 4 | Deployed (ok) | web 1.4.0 | 2.1 | 2026-01-02T03:00:00Z | Upgrade complete
      button "Compare 4 with…": dialog
    row: 3 | Failed (error) | web 1.3.0 | 2.1 | 2026-01-01T03:00:00Z | Upgrade "web" failed: timed out waiting for the condition
      button "Compare 3 with…": dialog
      button "Roll back to 3…": dialog, disabled The cluster does not let you write Secrets here
    row: 2 | Superseded | web 1.2.0 | 2.1 | 2026-01-01T03:00:00Z | Upgrade complete
      button "Compare 2 with…": dialog
      button "Roll back to 2…": dialog, disabled The cluster does not let you write Secrets here
    row: 1 | Superseded | web 1.0.0 | 2.1 | 2026-01-01T03:00:00Z | Install complete
      button "Compare 1 with…": dialog
      button "Roll back to 1…": dialog, disabled The cluster does not let you write Secrets here
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/one">one</a></summary>

```text
detailTab "History"
  table: Revision | Status | Chart | App version | Updated | Description
    row: 1 | Deployed (ok) | web 1.0.0 | 2.1 | 2026-01-01T03:00:00Z | Install complete
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/read-only">read-only</a></summary>

```text
detailTab "History"
  read-only: Read-only mode is on for prod
  table: Revision | Status | Chart | App version | Updated | Description
    row: 4 | Deployed (ok) | web 1.4.0 | 2.1 | 2026-01-02T03:00:00Z | Upgrade complete
      button "Compare 4 with…": dialog
    row: 3 | Failed (error) | web 1.3.0 | 2.1 | 2026-01-01T03:00:00Z | Upgrade "web" failed: timed out waiting for the condition
      button "Compare 3 with…": dialog
      button "Roll back to 3…": dialog
    row: 2 | Superseded | web 1.2.0 | 2.1 | 2026-01-01T03:00:00Z | Upgrade complete
      button "Compare 2 with…": dialog
      button "Roll back to 2…": dialog
    row: 1 | Superseded | web 1.0.0 | 2.1 | 2026-01-01T03:00:00Z | Install complete
      button "Compare 1 with…": dialog
      button "Roll back to 1…": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/revisions">revisions</a></summary>

```text
detailTab "History"
  table: Revision | Status | Chart | App version | Updated | Description
    row: 4 | Deployed (ok) | web 1.4.0 | 2.1 | 2026-01-02T03:00:00Z | Upgrade complete
      button "Compare 4 with…": dialog
    row: 3 | Failed (error) | web 1.3.0 | 2.1 | 2026-01-01T03:00:00Z | Upgrade "web" failed: timed out waiting for the condition
      button "Compare 3 with…": dialog
      button "Roll back to 3…": dialog
    row: 2 | Superseded | web 1.2.0 | 2.1 | 2026-01-01T03:00:00Z | Upgrade complete
      button "Compare 2 with…": dialog
      button "Roll back to 2…": dialog
    row: 1 | Superseded | web 1.0.0 | 2.1 | 2026-01-01T03:00:00Z | Install complete
      button "Compare 1 with…": dialog
      button "Roll back to 1…": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/roll-back">roll-back</a></summary>

```text
detailTab "History"
  dialog "Roll back web to revision 2?"
    input "Wait until its workloads are ready, at most 5 minutes": toggle
    input "Do not run its hooks": toggle
    text: Makes revision 5 of what revision 2 was. 7 objects of the chart are the same in both, and applied again.
    table "What happens to its objects (4)": What happens | Namespace | Object
      row: Change (info) | shop | Deployment/web
      row: Create (ok) | shop | Service/web-old
      row: Delete (error) | shop | Ingress/web
      row: Keep | shop | PersistentVolumeClaim/web-data
    section "The changes"
      diff: Now: revision 4 → Revision 2
        before
          | # Source: web/templates/secret.yaml
          | apiVersion: v1
          | data:
          |   password: •••••••• 9b1f04
          | kind: Secret
          | metadata:
          |   name: web
          | ---
          | # Source: web/templates/config.yaml
          | apiVersion: v1
          | kind: ConfigMap
          | metadata:
          |   name: web
          | data:
          |   tier: front
        after
          | # Source: web/templates/secret.yaml
          | apiVersion: v1
          | data:
          |   password: •••••••• 77ac3e
          | kind: Secret
          | metadata:
          |   name: web
          | ---
          | # Source: web/templates/config.yaml
          | apiVersion: v1
          | kind: ConfigMap
          | metadata:
          |   name: web
          | data:
          |   tier: back
    text: Runs its hooks: Job web-migrate.
    button "Roll back to revision 2": command
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/roll-back-loading">roll-back-loading</a></summary>

```text
detailTab "History"
  dialog "Roll back web to revision 2?"
    input "Wait until its workloads are ready, at most 5 minutes": toggle
    input "Overwrite what others changed in its objects, such as an edit by hand or an autoscaler. Without this, Helm stops at such a change": toggle, disabled
    input "Do not run its hooks": toggle, disabled
    text: loading
    text: loading
    button "Roll back to revision 2": command, disabled, loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/roll-back-to-failed">roll-back-to-failed</a></summary>

```text
detailTab "History"
  dialog "Roll back web to revision 3?"
    input "Wait until its workloads are ready, at most 5 minutes": toggle
    callout "Revision 3 failed when it was deployed": warn
    text: Makes revision 5 of what revision 3 was. 
    text: Nothing in its manifest differs from the latest revision
    button "Roll back to revision 3": command
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-history/uninstalled">uninstalled</a></summary>

```text
detailTab "History"
  table: Revision | Status | Chart | App version | Updated | Description
    row: 4 | Uninstalled | web 1.4.0 | 2.1 | 2026-01-02T03:00:00Z | Uninstallation complete
      button "Compare 4 with…": dialog
      button "Roll back to 4…": dialog
    row: 3 | Failed (error) | web 1.3.0 | 2.1 | 2026-01-01T03:00:00Z | Upgrade "web" failed: timed out waiting for the condition
      button "Compare 3 with…": dialog
      button "Roll back to 3…": dialog
    row: 2 | Superseded | web 1.2.0 | 2.1 | 2026-01-01T03:00:00Z | Upgrade complete
      button "Compare 2 with…": dialog
      button "Roll back to 2…": dialog
    row: 1 | Superseded | web 1.0.0 | 2.1 | 2026-01-01T03:00:00Z | Install complete
      button "Compare 1 with…": dialog
      button "Roll back to 1…": dialog
```

</details>

### helm-hooks

[helm-hooks.yaml](../../internal/plugin/ui/builtin/helm-hooks.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-hooks/hooks">hooks</a></summary>

```text
detailTab "Hooks"
  table: Hook | Runs on | Weight | Last run | Ended | Deleted
    row: Job/web-migrate | [pre-upgrade] [pre-rollback] | -5 | Succeeded (ok) | 2026-01-02T03:00:09Z | [before-hook-creation]
    row: Pod/web-test | [test] | 0 | Never | — | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-hooks/loading">loading</a></summary>

```text
detailTab "Hooks"
  table: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-hooks/none">none</a></summary>

```text
detailTab "Hooks"
  table: Hook | Runs on | Weight | Last run | Ended | Deleted
  empty: This release has no hooks
```

</details>

### helm-manifest

[helm-manifest.yaml](../../internal/plugin/ui/builtin/helm-manifest.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-manifest/empty">empty</a></summary>

```text
detailTab "Manifest"
  form "of"
    input "Revision": select, 1, required
  text: This revision has no objects
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-manifest/latest">latest</a></summary>

```text
detailTab "Manifest"
  form "of"
    input "Revision": select, 4, required
  button "Show what its Secrets hold": dialog
  code "manifest.yaml": yaml
    | # Source: web/templates/secret.yaml
    | apiVersion: v1
    | data:
    |   password: ••••••••
    | kind: Secret
    | metadata:
    |   name: web
    | ---
    | # Source: web/templates/config.yaml
    | apiVersion: v1
    | kind: ConfigMap
    | metadata:
    |   name: web
    | data:
    |   tier: front
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-manifest/loading">loading</a></summary>

```text
detailTab "Manifest"
  form "of"
    input "Revision": select, disabled
  text: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-manifest/shown">shown</a></summary>

```text
detailTab "Manifest"
  dialog "Manifest of web, revision 4"
    code "manifest.yaml": yaml
      | # Source: web/templates/secret.yaml
      | apiVersion: v1
      | data:
      |   password: aHVudGVyMg==
      | kind: Secret
      | metadata:
      |   name: web
      | ---
      | # Source: web/templates/config.yaml
      | apiVersion: v1
      | kind: ConfigMap
      | metadata:
      |   name: web
      | data:
      |   tier: front
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-manifest/too-large">too-large</a></summary>

```text
detailTab "Manifest"
  form "of"
    input "Revision": select, 3, required
  text: This revision is too large to be here
  button "Show what its Secrets hold": dialog
```

</details>

### helm-notes

[helm-notes.yaml](../../internal/plugin/ui/builtin/helm-notes.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-notes/loading">loading</a></summary>

```text
detailTab "Notes"
  text: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-notes/none">none</a></summary>

```text
detailTab "Notes"
  text: The chart has no notes
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-notes/notes">notes</a></summary>

```text
detailTab "Notes"
  code: text
    | Thank you for installing web.
    | 
    | Its address:
    |   kubectl get ingress web
```

</details>

### helm-overview

[helm-overview.yaml](../../internal/plugin/ui/builtin/helm-overview.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/damaged">damaged</a></summary>

```text
detailTab "Overview"
  callout "Revision 5 cannot be read": error, What this page shows is revision 4. Secret sh.helm.release.v1.web.v5 holds no release: gzip: invalid header
  field "Status": Deployed (ok)
  field "Revision": 4
  field "Chart": web 1.4.0
  field "App version": 2.1
  field "Updated": 2026-01-02T03:00:00Z
  field "First installed": 2025-11-02T10:00:00Z
  field "Namespace": shop
  field "Last action": Upgrade complete
  field "About the chart": The web site of the shop
  field "Home": example.com/web <https://example.com/web>
  button "Roll back…": navigate
  button "Run its tests": command, asks Run the tests of web?
  button "Uninstall…": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/delete-history">delete-history</a></summary>

```text
detailTab "Overview"
  dialog "Delete the history of web?"
    text: Deletes the 4 revisions that Helm kept. It cannot be rolled back then.
    button "Delete the history": command
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/deployed">deployed</a></summary>

```text
detailTab "Overview"
  field "Status": Deployed (ok)
  field "Revision": 4
  field "Chart": web 1.4.0
  field "App version": 2.1
  field "Updated": 2026-01-02T03:00:00Z
  field "First installed": 2025-11-02T10:00:00Z
  field "Namespace": shop
  field "Last action": Upgrade complete
  field "About the chart": The web site of the shop
  field "Home": example.com/web <https://example.com/web>
  button "Roll back…": navigate
  button "Run its tests": command, asks Run the tests of web?
  button "Uninstall…": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/failed">failed</a></summary>

```text
detailTab "Overview"
  callout "Revision 4 failed": error, Revision 2 is the last that was deployed. Helm says: Upgrade "web" failed: context deadline exceeded
    button "Show the history": navigate
  field "Status": Failed (error)
  field "Revision": 4
  field "Chart": web 1.4.0
  field "App version": 2.1
  field "Updated": 2026-01-02T03:00:00Z
  field "First installed": 2025-11-02T10:00:00Z
  field "Namespace": shop
  field "About the chart": The web site of the shop
  field "Home": example.com/web <https://example.com/web>
  button "Roll back…": navigate
  button "Run its tests": command, asks Run the tests of web?
  button "Uninstall…": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/loading">loading</a></summary>

```text
detailTab "Overview"
  callout: loading
  field "Status": Deployed (ok)
  field "Revision": 4
  field "Chart": web 1.4.0
  field "App version": 2.1
  field "Updated": 2026-01-02T03:00:00Z
  field "First installed": (loading)
  field "Namespace": shop
  field "Last action": (loading)
  field "About the chart": (loading)
  field "Home": (loading)
  callout: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/no-permission">no-permission</a></summary>

```text
detailTab "Overview"
  field "Status": Deployed (ok)
  field "Revision": 4
  field "Chart": web 1.4.0
  field "App version": 2.1
  field "Updated": 2026-01-02T03:00:00Z
  field "First installed": 2025-11-02T10:00:00Z
  field "Namespace": shop
  field "Last action": Upgrade complete
  field "About the chart": The web site of the shop
  field "Home": example.com/web <https://example.com/web>
  button "Roll back…": navigate
  button "Run its tests": command, disabled The chart has no tests, asks Run the tests of web?
  button "Uninstall…": dialog, disabled The cluster does not let you delete Secrets here
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/no-secrets">no-secrets</a></summary>

```text
detailTab "Overview"
  callout "The Secrets of this release cannot be read": error, data source helm failed: the cluster does not let you read the Secrets of the release
  field "Status": Deployed (ok)
  field "Revision": 4
  field "Chart": web 1.4.0
  field "App version": 2.1
  field "Updated": 2026-01-02T03:00:00Z
  field "Namespace": shop
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/pending">pending</a></summary>

```text
detailTab "Overview"
  callout "Helm is in the middle of an action: Pending Upgrade": warn, It began 11 months ago. If nothing runs any more, Helm was interrupted, and refuses an upgrade until the release is rolled back to a revision that was deployed, such as 2.
  field "Status": Pending Upgrade (info)
  field "Revision": 4
  field "Chart": web 1.4.0
  field "App version": 2.1
  field "Updated": 2026-01-02T03:00:00Z
  field "First installed": 2025-11-02T10:00:00Z
  field "Namespace": shop
  field "Last action": Preparing upgrade
  field "About the chart": The web site of the shop
  field "Home": example.com/web <https://example.com/web>
  button "Roll back…": navigate
  button "Run its tests": command, asks Run the tests of web?
  button "Uninstall…": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/rolling-back">rolling-back</a></summary>

```text
detailTab "Overview"
  callout "Roll back web to revision 2…": info, Helm is at work. This can take minutes, and goes on when you leave this page. When you quit klados, it gives Helm 10 seconds to finish, and then stops it: a rollback is marked as failed.
  field "Status": Deployed (ok)
  field "Revision": 4
  field "Chart": web 1.4.0
  field "App version": 2.1
  field "Updated": 2026-01-02T03:00:00Z
  field "First installed": 2025-11-02T10:00:00Z
  field "Namespace": shop
  field "Last action": Upgrade complete
  field "About the chart": The web site of the shop
  field "Home": example.com/web <https://example.com/web>
  button "Roll back…": navigate
  button "Run its tests": command, asks Run the tests of web?
  button "Uninstall…": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/tests-failed">tests-failed</a></summary>

```text
detailTab "Overview"
  callout "Test web: failed": error, 1 error occurred: pod web-test failed
  code "Logs of the tests": log
    | POD LOGS: web-test
    | connection refused
  field "Status": Deployed (ok)
  field "Revision": 4
  field "Chart": web 1.4.0
  field "App version": 2.1
  field "Updated": 2026-01-02T03:00:00Z
  field "First installed": 2025-11-02T10:00:00Z
  field "Namespace": shop
  field "Last action": Upgrade complete
  field "About the chart": The web site of the shop
  field "Home": example.com/web <https://example.com/web>
  button "Roll back…": navigate
  button "Run its tests": command, asks Run the tests of web?
  button "Uninstall…": dialog
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/uninstall">uninstall</a></summary>

```text
detailTab "Overview"
  dialog "Uninstall web?"
    input "Keep its history, to roll back to later": toggle
    input "Do not run its hooks": toggle
    text: Deletes 2 objects of the cluster, and what they own. What an object has stored outside of the chart, such as the claims of a StatefulSet, stays.
    table "What happens to its objects (3)": What happens | Namespace | Object
      row: Delete (error) | shop | Deployment/web
      row: Delete (error) | — | ClusterRole/web
      row: Keep (ok) | shop | PersistentVolumeClaim/web-data
    text: Helm keeps 1 object, as the chart says.
    text: Runs its hooks: Job web-cleanup.
    button "Uninstall": command
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/uninstall-loading">uninstall-loading</a></summary>

```text
detailTab "Overview"
  dialog "Uninstall web?"
    input "Keep its history, to roll back to later": toggle
    input "Do not run its hooks": toggle, disabled
    text: loading
    table: loading
    button "Uninstall": command, disabled, loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-overview/uninstalled">uninstalled</a></summary>

```text
detailTab "Overview"
  callout "Uninstalled": info, Only its history is left. A rollback to one of its revisions installs it again.
  field "Status": Uninstalled
  field "Revision": 4
  field "Chart": web 1.4.0
  field "App version": 2.1
  field "Updated": 2026-01-02T03:00:00Z
  field "First installed": 2025-11-02T10:00:00Z
  field "Namespace": shop
  field "Last action": Uninstallation complete
  field "About the chart": The web site of the shop
  field "Home": example.com/web <https://example.com/web>
  button "Roll back…": navigate
  button "Delete its history…": dialog
```

</details>

### helm-resources

[helm-resources.yaml](../../internal/plugin/ui/builtin/helm-resources.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-resources/all-there">all-there</a></summary>

```text
detailTab "Resources"
  table "Objects of the release (5)": State | Object | Namespace | Note
    row: 3/3 (ok) | Deployment/web | shop | —
    row: CrashLoopBackOff (error) | Pod/debug | shop | —
    row: Exists | Service/web | shop | —
    row: Exists | PersistentVolumeClaim/web-data | shop | Helm keeps it when it uninstalls the release
    row: Exists | ClusterRole/web | — | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-resources/loading">loading</a></summary>

```text
detailTab "Resources"
  callout: loading
  table: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-resources/missing">missing</a></summary>

```text
detailTab "Resources"
  callout "1 object of 8 is missing in the cluster": error, Somebody deleted what Helm made, or Helm did not get to make it. An upgrade or a rollback makes it again.
  callout "2 objects could not be read": warn
  table "Objects of the release (8)": State | Object | Namespace | Note
    row: Missing (error) | ConfigMap/web | shop | —
    row: Unknown (warn) {the cluster does not let you read it} | Secret/web | shop | the cluster does not let you read it
    row: Unknown (warn) {the cluster does not serve this kind} | Widget/web {Kind Widget is not served by this cluster} | shop | the cluster does not serve this kind
    row: 3/3 (ok) | Deployment/web | shop | —
    row: CrashLoopBackOff (error) | Pod/debug | shop | —
    row: Exists | Service/web | shop | —
    row: Exists | PersistentVolumeClaim/web-data | shop | Helm keeps it when it uninstalls the release
    row: Exists | ClusterRole/web | — | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-resources/none">none</a></summary>

```text
detailTab "Resources"
  table "Objects of the release (0)": State | Object | Namespace | Note
  empty: The release has no objects
```

</details>

### helm-values

[helm-values.yaml](../../internal/plugin/ui/builtin/helm-values.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-values/computed">computed</a></summary>

```text
detailTab "Values"
  form "of"
    input "Revision": select, 3, required
    input "With the chart's defaults": toggle, true
  text: Values may hold passwords, so they are hidden until you ask for them
  button "Show values": dialog
  code "values.yaml": yaml
    | image:
    |   tag: ••••••••
    | db:
    |   dsn: ••••••••
    | replicas: ••••••••
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-values/hidden">hidden</a></summary>

```text
detailTab "Values"
  form "of"
    input "Revision": select, 4, required
    input "With the chart's defaults": toggle
  text: Values may hold passwords, so they are hidden until you ask for them
  button "Show values": dialog
  code "values.yaml": yaml
    | db:
    |   dsn: ••••••••
    |   tls: true
    | replicas: ••••••••
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-values/loading">loading</a></summary>

```text
detailTab "Values"
  form "of"
    input "Revision": select, disabled
    input "With the chart's defaults": toggle
  text: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-values/no-secrets">no-secrets</a></summary>

```text
detailTab "Values"
  form "of"
    input "Revision": select, disabled, data source helm failed: the cluster does not let you read the Secrets of the release
    input "With the chart's defaults": toggle
  text: error: data source hidden failed: the cluster does not let you read the Secrets of the release
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-values/none">none</a></summary>

```text
detailTab "Values"
  form "of"
    input "Revision": select, 2, required
    input "With the chart's defaults": toggle
  text: This revision was given no values: it has the defaults of its chart
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-values/shown">shown</a></summary>

```text
detailTab "Values"
  dialog "Values of web, revision 4"
    code "values.yaml": yaml
      | db:
      |   dsn: pg://shop:hunter2@db
      |   tls: true
      | replicas: 3
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/helm-values/too-large">too-large</a></summary>

```text
detailTab "Values"
  form "of"
    input "Revision": select, 3, required
    input "With the chart's defaults": toggle
  text: This revision is too large to be here. Show its values to read them
  text: Values may hold passwords, so they are hidden until you ask for them
  button "Show values": dialog
```

</details>

### hpa

[hpa.yaml](../../internal/plugin/ui/builtin/hpa.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/hpa/empty">empty</a></summary>

```text
detailTab "Scaling"
  section "Replicas"
    field "current: 0": 0% min: 1, max: 1 (info)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/hpa/full">full</a></summary>

```text
detailTab "Scaling"
  field "Scale Target": Deployment/web
  section "Replicas"
    field "current: 4 (desired: 6)": 25% min: 2, max: 10 (info)
  section "Metrics"
    table: Type | Name | Target | Current
      row: Resource | cpu | 80% | 120%
      row: Resource | memory | 500Mi | 410Mi
      row: Pods | requests_per_second | 1k | 870
      row: Object | queue_depth | 100 | 42
      row: External | sqs_messages | 30 | <unknown>
  section "Scaling Behavior"
    card "Scale Up"
      field "Stabilization": 0s
      field "Select Policy": Max
      field "Policies": [100 Percent per 15s] [4 Pods per 15s]
    card "Scale Down"
      field "Stabilization": 300s
      field "Policies": [10 Percent per 60s]
  section "Conditions"
    condition "AbleToScale": True, SucceededRescale, the HPA controller was able to update the target scale to 6, 2026-12-19T09:00:00Z
    condition "ScalingLimited": False, DesiredWithinRange, the desired count is within the acceptable range, 2026-12-19T09:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/hpa/no-status">no-status</a></summary>

```text
detailTab "Scaling"
  field "Scale Target": Deployment/web
  section "Replicas"
    field "current: 0": 0% min: 1, max: 10 (info)
  section "Metrics"
    table: Type | Name | Target | Current
      row: Resource | cpu | 80% | <unknown>
      row: Resource | memory | 500Mi | <unknown>
      row: Pods | requests_per_second | 1k | <unknown>
      row: Object | queue_depth | 100 | <unknown>
      row: External | sqs_messages | 30 | <unknown>
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/hpa/one-size">one-size</a></summary>

```text
detailTab "Scaling"
  field "Scale Target": Deployment/web
  section "Replicas"
    field "current: 3": 100% min: 3, max: 3 (info)
  section "Metrics"
    table: Type | Name | Target | Current
      row: ContainerResource | cpu | 60% | 41%
      row: Resource | — | — | <unknown>
      row: — | — | — | <unknown>
  section "Scaling Behavior"
    card "Scale Down"
      field "Select Policy": Disabled
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/hpa/same-metric-two-selectors">same-metric-two-selectors</a></summary>

```text
detailTab "Scaling"
  field "Scale Target": Deployment/web
  section "Replicas"
    field "current: 4 (desired: 6)": 25% min: 2, max: 10 (info)
  section "Metrics"
    table: Type | Name | Target | Current
      row: External | queue_depth{queue=orders} | 30 | 11
      row: External | queue_depth{queue=mails,tier notin (test)} | 50 | 22
```

</details>

### ingress

[ingress.yaml](../../internal/plugin/ui/builtin/ingress.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/ingress/default-backend">default-backend</a></summary>

```text
detailTab "Rules"
  field "Default Backend": fallback:80
  section "Rules"
    empty: No rules
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/ingress/full">full</a></summary>

```text
detailTab "Rules"
  field "Default Backend": fallback:80
  section "Rules"
    card "shop.example.com"
      button "Open": external
      table: Path | Type | Backend
        row: /cart | Prefix | cart:http
        row: / | Prefix | web:8080
        row: /assets | Exact | StorageBucket/assets
    card "*.preview.example.com"
      table: Path | Type | Backend
        row: / | ImplementationSpecific | preview:80
    card "*"
      table: Path | Type | Backend
        row: /healthz | Exact | web:8080
    card "parked.example.com"
      button "Open": external
  table "TLS": Secret | Hosts
    row: shop-tls | [shop.example.com] [*.preview.example.com]
    row: — | [parked.example.com]
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/ingress/no-spec">no-spec</a></summary>

```text
detailTab "Rules"
  section "Rules"
    empty: No rules
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/ingress/odd">odd</a></summary>

```text
detailTab "Rules"
  section "Rules"
    card "a.example.com"
      button "Open": external
      table: Path | Type | Backend
        row: / | — | —
        row: /x | — | web:?
    card "b.example.com"
      button "Open": external
  table "TLS": Secret | Hosts
    row: — | —
```

</details>

### limitrange

[limitrange.yaml](../../internal/plugin/ui/builtin/limitrange.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/limitrange/full">full</a></summary>

```text
detailTab "Limits"
  card "Limit 1": Container
    table: Resource | Default | Default Request | Min | Max | Max L/R Ratio
      row: cpu | 500m | 100m | 10m | 2 | 10
      row: memory | 512Mi | 128Mi | — | 4Gi | —
  card "Limit 2": Pod
    table: Resource | Default | Default Request | Min | Max | Max L/R Ratio
      row: cpu | — | — | — | 4 | —
  card "Limit 3": PersistentVolumeClaim
    table: Resource | Default | Default Request | Min | Max | Max L/R Ratio
      row: storage | — | — | 1Gi | 100Gi | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/limitrange/no-type">no-type</a></summary>

```text
detailTab "Limits"
  card "Limit 1": Unknown
    table: Resource | Default | Default Request | Min | Max | Max L/R Ratio
      row: cpu | — | — | — | 1 | —
  card "Limit 2": Pod
    table: Resource | Default | Default Request | Min | Max | Max L/R Ratio
    empty: Nothing to show
  card "Limit 3": PersistentVolumeClaim
    table: Resource | Default | Default Request | Min | Max | Max L/R Ratio
    empty: Nothing to show
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/limitrange/none">none</a></summary>

```text
detailTab "Limits"
  empty: No limits
```

</details>

### netpol

[netpol.yaml](../../internal/plugin/ui/builtin/netpol.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/netpol/allow-all-ingress">allow-all-ingress</a></summary>

```text
detailTab "Rules"
  field "Applies To": [app=web] [track in (canary,stable)]
  field "Policy Types": Ingress
  section "Ingress Rules"
    table: From | Ports
      row: Any source | All ports
  text: All ingress not explicitly allowed by this or another policy is denied. This policy does not restrict egress.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/netpol/default-deny">default-deny</a></summary>

```text
detailTab "Rules"
  field "Applies To": All pods in namespace (warn)
  field "Policy Types": Ingress + Egress
  section "Ingress Rules"
    text: Deny all ingress
  section "Egress Rules"
    text: Deny all egress
  text: All ingress and egress not explicitly allowed by this or another policy is denied.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/netpol/egress-only">egress-only</a></summary>

```text
detailTab "Rules"
  field "Applies To": [track in (canary,stable)]
  field "Policy Types": Egress
  section "Egress Rules"
    table: To | Ports
      row: [Pod: any in namespaces with team] | [53/UDP] [32000-32768/TCP] [*/SCTP]
      row: Any destination | All ports
  text: All egress not explicitly allowed by this or another policy is denied. This policy does not restrict ingress.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/netpol/empty-lists">empty-lists</a></summary>

```text
detailTab "Rules"
  field "Applies To": [app=web] [track in (canary,stable)]
  field "Policy Types": Ingress + Egress
  section "Ingress Rules"
    text: Deny all ingress
  section "Egress Rules"
    text: Deny all egress
  text: All ingress and egress not explicitly allowed by this or another policy is denied.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/netpol/full">full</a></summary>

```text
detailTab "Rules"
  field "Applies To": [app=web] [track in (canary,stable)]
  field "Policy Types": Ingress + Egress
  section "Ingress Rules"
    table: From | Ports
      row: [Pod: app=proxy in namespaces with kubernetes.io/metadata.name=edge] [Pod: app=worker in this namespace] [Pod: any in namespaces with team=ops] [Pod: any in this namespace] [Pod: any in any namespace] | [8080/TCP] [metrics/TCP]
      row: [10.0.0.0/8 except 10.1.0.0/16, 10.2.0.0/16] [2001:db8::/32 except 2001:db8:1::/48] | All ports
  section "Egress Rules"
    table: To | Ports
      row: [Pod: any in namespaces with team] | [53/UDP] [32000-32768/TCP] [*/SCTP]
      row: Any destination | All ports
  text: All ingress and egress not explicitly allowed by this or another policy is denied.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/netpol/no-spec">no-spec</a></summary>

```text
detailTab "Rules"
  field "Applies To": All pods in namespace (warn)
  field "Policy Types": Ingress
  section "Ingress Rules"
    text: Deny all ingress
  text: All ingress not explicitly allowed by this or another policy is denied. This policy does not restrict egress.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/netpol/no-types">no-types</a></summary>

```text
detailTab "Rules"
  field "Applies To": [app=web] [track in (canary,stable)]
  field "Policy Types": Ingress + Egress
  section "Ingress Rules"
    text: Deny all ingress
  section "Egress Rules"
    table: To | Ports
      row: [Pod: any in namespaces with team] | [53/UDP] [32000-32768/TCP] [*/SCTP]
      row: Any destination | All ports
  text: All ingress and egress not explicitly allowed by this or another policy is denied.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/netpol/unknown-peer">unknown-peer</a></summary>

```text
detailTab "Rules"
  field "Applies To": [app=web] [track in (canary,stable)]
  field "Policy Types": Ingress
  section "Ingress Rules"
    table: From | Ports
      row: [Unknown peer] | All ports
  text: All ingress not explicitly allowed by this or another policy is denied. This policy does not restrict egress.
```

</details>

### node

[node.yaml](../../internal/plugin/ui/builtin/node.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/node/full">full</a></summary>

```text
detailTab "Conditions"
  condition "MemoryPressure": True, KubeletHasInsufficientMemory, kubelet has insufficient memory available: 312Mi of 32Gi are left, below the soft eviction threshold of 500Mi since 4 minutes, 2026-12-19T09:00:00Z
  condition "DiskPressure": False, KubeletHasNoDiskPressure, kubelet has no disk pressure, 2026-12-19T09:00:00Z
  condition "KernelDeadlock": False, KernelHasNoDeadlock, kernel has no deadlock, 2026-12-19T09:00:00Z
  condition "Ready": Unknown, NodeStatusUnknown, Kubelet stopped posting node status., 2026-12-19T09:00:00Z
  table "Taints": Key | Value | Effect
    row: dedicated | gpu | NoSchedule
    row: node.kubernetes.io/memory-pressure | — | NoExecute
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/node/no-status">no-status</a></summary>

```text
detailTab "Conditions"
  table "Taints": Key | Value | Effect
  empty: No taints
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/node/none">none</a></summary>

```text
detailTab "Conditions"
  table "Taints": Key | Value | Effect
  empty: No taints
```

</details>

### overview

[overview.yaml](../../internal/plugin/ui/builtin/overview.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/overview/bare">bare</a></summary>

```text
detailTab "Overview"
  section "Details"
    overview: of Widget shop/gadget
  section "Labels (0)"
    button "Add label": dialog
    text: No labels.
  section "Annotations (0)"
    button "Add annotation": dialog
    text: No annotations.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/overview/helm">helm</a></summary>

```text
detailTab "Overview"
  section "Details"
    overview: of HelmRelease shop/gadget
      field "Chart": web-4.2.0
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/overview/node">node</a></summary>

```text
detailTab "Overview"
  section "Details"
    overview: of Node worker-1
      field "Status": Ready (ok)
      field "Pods": 1,110
      field "Unschedulable": false
  section "Labels (0)"
    button "Add label": dialog
    text: No labels.
  section "Annotations (0)"
    button "Add annotation": dialog
    text: No annotations.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/overview/pod">pod</a></summary>

```text
detailTab "Overview"
  section "Details"
    overview: of Pod shop/web-7d9f6c-x2x9k
      button "ReplicaSet web-7d9f6c": open
      field "Node": worker-1
      field "Status": Running (ok)
      field "Pod IP": 10.0.3.7
      field "Service Account": web
      field "Age": 2026-12-19T12:00:00Z
      field "Restarts": 2
      field "Team": —
  section "Containers (2)"
    card "app": Running (ok) {Ready}
      button "Logs": openPanel
      button "Shell": openPanel
      tab "Details": open
        field "Image": registry.example.com/shop/web:4.2.0
        field "Running for": 2026-12-20T09:30:00Z
        field "Restarts": 2 (warn)
        field "Last exit": OOMKilled (exit 137 · SIGKILL, out of memory) (error)
        field "Ended": 2026-12-20T09:29:58Z
        field "CPU": 24% 120m of 500m, requests 100m
        field "Memory": 75% 192 MiB of 256Mi, requests 128Mi (warn)
        field "Ports": [8080/TCP http] [19090:9090/UDP]
        field "Probes": [liveness HTTP :8080/healthz] [readiness TCP :8080] [startup exec]
      tab "Environment": 8
      tab "Mounts": 5
    card "metrics": Running (ok) {Ready}
      button "Logs": openPanel
      button "Shell": openPanel
      tab "Details": open
        field "Image": registry.example.com/metrics:2
        field "Running for": 2026-12-19T12:00:30Z
        field "CPU": uses 4m · no limit
        field "Memory": uses 20 MiB · requests 32Mi · no limit
  section "Sidecars"
    card "proxy": Running (ok) {Ready}
      button "Logs": openPanel
      button "Shell": openPanel
      tab "Details": open
        field "Image": registry.example.com/proxy:1.9
        field "Running for": 2026-12-19T12:00:21Z
        field "Ports": [15001/TCP]
  section "Init containers": collapsed
    card "migrate": Completed (exit 0) (ok)
      button "Logs": openPanel
      tab "Details": open
        field "Image": registry.example.com/shop/migrate:4.2.0
        field "Exit": exit 0 · success
        field "Ended": 2026-12-19T12:00:20Z
  section "Conditions"
    condition "Ready": True, 2026-12-19T12:00:40Z
    condition "PodScheduled": True, 2026-12-19T12:00:00Z
  section "Labels (2)"
    button "Add label": dialog
    table: Key | Value
      row: app.kubernetes.io/name | web
        button "Edit": dialog
        button "Remove": patch, asks Remove the label app.kubernetes.io/name?
      row: pod-template-hash | 7d9f6c
        button "Edit": dialog
        button "Remove": patch, asks Remove the label pod-template-hash?
  section "Annotations (2)"
    button "Add annotation": dialog
    table: Key | Value
      row: example.com/note | Restarted by hand after the release of the 18th, see the ticket
        button "Edit": dialog
        button "Remove": patch, asks Remove the annotation example.com/note?
      row: prometheus.io/scrape | true
        button "Edit": dialog
        button "Remove": patch, asks Remove the annotation prometheus.io/scrape?
  section "Tolerations (3)"
    item "node.kubernetes.io/not-ready Exists — NoExecute (300s)"
    item "gpu =true — All"
    item "* Exists — All"
  section "Finalizers"
    item "example.com/drain-connections"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/overview/pod-crash">pod-crash</a></summary>

```text
detailTab "Overview"
  section "Details"
    overview: of Pod shop/web-7d9f6c-x2x9k
      button "ReplicaSet web-7d9f6c": open
      field "Node": worker-1
      field "Status": Running (ok)
      field "Pod IP": 10.0.3.7
      field "Service Account": web
      field "Age": 2026-12-19T12:00:00Z
      field "Restarts": 2
      field "Team": —
  section "Containers (2)"
    card "app": CrashLoopBackOff (error)
      button "Logs": openPanel
      text: back-off 5m0s restarting failed container
      tab "Details": open
        field "Image": registry.example.com/shop/web:4.2.0
        field "Restarts": 7 (warn)
        field "Last exit": Error (exit 1 · application error) (error)
        field "Ended": 2026-12-20T11:58:00Z
        field "CPU": requests 100m · limit 500m
        field "Memory": requests 128Mi · limit 256Mi
        field "Ports": [8080/TCP http] [19090:9090/UDP]
        field "Probes": [liveness HTTP :8080/healthz] [readiness TCP :8080] [startup exec]
      tab "Environment": 8
      tab "Mounts": 5
    card "metrics": Terminated (exit 3) (error)
      button "Logs": openPanel
      tab "Details": open
        field "Image": registry.example.com/metrics:2
        field "Exit": exit 3 · unknown code
        field "Ended": 2026-12-20T11:58:00Z
        field "Memory": requests 32Mi · no limit
  section "Sidecars"
    card "proxy": Running (ok) {Ready}
      button "Logs": openPanel
      button "Shell": openPanel
      tab "Details": open
        field "Image": registry.example.com/proxy:1.9
        field "Running for": 2026-12-19T12:00:21Z
        field "Ports": [15001/TCP]
  section "Init containers": collapsed
    card "migrate": Completed (exit 0) (ok)
      button "Logs": openPanel
      tab "Details": open
        field "Image": registry.example.com/shop/migrate:4.2.0
        field "Exit": exit 0 · success
        field "Ended": 2026-12-19T12:00:20Z
  section "Conditions"
    condition "Ready": True, 2026-12-19T12:00:40Z
    condition "PodScheduled": True, 2026-12-19T12:00:00Z
  section "Labels (2)"
    button "Add label": dialog
    table: Key | Value
      row: app.kubernetes.io/name | web
        button "Edit": dialog
        button "Remove": patch, asks Remove the label app.kubernetes.io/name?
      row: pod-template-hash | 7d9f6c
        button "Edit": dialog
        button "Remove": patch, asks Remove the label pod-template-hash?
  section "Annotations (2)"
    button "Add annotation": dialog
    table: Key | Value
      row: example.com/note | Restarted by hand after the release of the 18th, see the ticket
        button "Edit": dialog
        button "Remove": patch, asks Remove the annotation example.com/note?
      row: prometheus.io/scrape | true
        button "Edit": dialog
        button "Remove": patch, asks Remove the annotation prometheus.io/scrape?
  section "Tolerations (3)"
    item "node.kubernetes.io/not-ready Exists — NoExecute (300s)"
    item "gpu =true — All"
    item "* Exists — All"
  section "Finalizers"
    item "example.com/drain-connections"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/overview/pod-env">pod-env</a></summary>

```text
detailTab "Overview"
  section "Details"
    overview: of Pod shop/web-7d9f6c-x2x9k
      button "ReplicaSet web-7d9f6c": open
      field "Node": worker-1
      field "Status": Running (ok)
      field "Pod IP": 10.0.3.7
      field "Service Account": web
      field "Age": 2026-12-19T12:00:00Z
      field "Restarts": 2
      field "Team": —
  section "Containers (2)"
    card "app": Running (ok) {Ready}
      button "Logs": openPanel
      button "Shell": openPanel
      tab "Details"
      tab "Environment": 8, open
        table: Name | Value | From
          row: FEATURE_* | every key | ConfigMap features
          row: * | every key | Secret keys
          row: MODE | production | —
          row: DB_PASSWORD | key password | Secret db
          row: REGION | key region | ConfigMap site
          row: POD_IP | field status.podIP | —
          row: CPUS | resource limits.cpu | —
          row: EMPTY | — | —
      tab "Mounts": 5
    card "metrics": Running (ok) {Ready}
      button "Logs": openPanel
      button "Shell": openPanel
      tab "Details": open
        field "Image": registry.example.com/metrics:2
        field "Running for": 2026-12-19T12:00:30Z
        field "CPU": uses 4m · no limit
        field "Memory": uses 20 MiB · requests 32Mi · no limit
  section "Sidecars"
    card "proxy": Running (ok) {Ready}
      button "Logs": openPanel
      button "Shell": openPanel
      tab "Details": open
        field "Image": registry.example.com/proxy:1.9
        field "Running for": 2026-12-19T12:00:21Z
        field "Ports": [15001/TCP]
  section "Init containers": collapsed
    card "migrate": Completed (exit 0) (ok)
      button "Logs": openPanel
      tab "Details": open
        field "Image": registry.example.com/shop/migrate:4.2.0
        field "Exit": exit 0 · success
        field "Ended": 2026-12-19T12:00:20Z
  section "Conditions"
    condition "Ready": True, 2026-12-19T12:00:40Z
    condition "PodScheduled": True, 2026-12-19T12:00:00Z
  section "Labels (2)"
    button "Add label": dialog
    table: Key | Value
      row: app.kubernetes.io/name | web
        button "Edit": dialog
        button "Remove": patch, asks Remove the label app.kubernetes.io/name?
      row: pod-template-hash | 7d9f6c
        button "Edit": dialog
        button "Remove": patch, asks Remove the label pod-template-hash?
  section "Annotations (2)"
    button "Add annotation": dialog
    table: Key | Value
      row: example.com/note | Restarted by hand after the release of the 18th, see the ticket
        button "Edit": dialog
        button "Remove": patch, asks Remove the annotation example.com/note?
      row: prometheus.io/scrape | true
        button "Edit": dialog
        button "Remove": patch, asks Remove the annotation prometheus.io/scrape?
  section "Tolerations (3)"
    item "node.kubernetes.io/not-ready Exists — NoExecute (300s)"
    item "gpu =true — All"
    item "* Exists — All"
  section "Finalizers"
    item "example.com/drain-connections"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/overview/pod-mounts">pod-mounts</a></summary>

```text
detailTab "Overview"
  section "Details"
    overview: of Pod shop/web-7d9f6c-x2x9k
      button "ReplicaSet web-7d9f6c": open
      field "Node": worker-1
      field "Status": Running (ok)
      field "Pod IP": 10.0.3.7
      field "Service Account": web
      field "Age": 2026-12-19T12:00:00Z
      field "Restarts": 2
      field "Team": —
  section "Containers (2)"
    card "app": Running (ok) {Ready}
      button "Logs": openPanel
      button "Shell": openPanel
      tab "Details"
      tab "Environment": 8
      tab "Mounts": 5, open
        table: Path | Sub-path | Access | From | Volume
          row: /var/lib/web | — | read and write | PersistentVolumeClaim web-data | data (persistentVolumeClaim)
          row: /etc/web/site.yaml | site.yaml | read only | ConfigMap site | config (configMap)
          row: /tmp | — | read and write | — | tmp (emptyDir)
          row: /host/log | — | read only | — | hostPath /var/log
          row: /gone | — | read and write | — | gone
    card "metrics": Running (ok) {Ready}
      button "Logs": openPanel
      button "Shell": openPanel
      tab "Details": open
        field "Image": registry.example.com/metrics:2
        field "Running for": 2026-12-19T12:00:30Z
        field "CPU": uses 4m · no limit
        field "Memory": uses 20 MiB · requests 32Mi · no limit
  section "Sidecars"
    card "proxy": Running (ok) {Ready}
      button "Logs": openPanel
      button "Shell": openPanel
      tab "Details": open
        field "Image": registry.example.com/proxy:1.9
        field "Running for": 2026-12-19T12:00:21Z
        field "Ports": [15001/TCP]
  section "Init containers": collapsed
    card "migrate": Completed (exit 0) (ok)
      button "Logs": openPanel
      tab "Details": open
        field "Image": registry.example.com/shop/migrate:4.2.0
        field "Exit": exit 0 · success
        field "Ended": 2026-12-19T12:00:20Z
  section "Conditions"
    condition "Ready": True, 2026-12-19T12:00:40Z
    condition "PodScheduled": True, 2026-12-19T12:00:00Z
  section "Labels (2)"
    button "Add label": dialog
    table: Key | Value
      row: app.kubernetes.io/name | web
        button "Edit": dialog
        button "Remove": patch, asks Remove the label app.kubernetes.io/name?
      row: pod-template-hash | 7d9f6c
        button "Edit": dialog
        button "Remove": patch, asks Remove the label pod-template-hash?
  section "Annotations (2)"
    button "Add annotation": dialog
    table: Key | Value
      row: example.com/note | Restarted by hand after the release of the 18th, see the ticket
        button "Edit": dialog
        button "Remove": patch, asks Remove the annotation example.com/note?
      row: prometheus.io/scrape | true
        button "Edit": dialog
        button "Remove": patch, asks Remove the annotation prometheus.io/scrape?
  section "Tolerations (3)"
    item "node.kubernetes.io/not-ready Exists — NoExecute (300s)"
    item "gpu =true — All"
    item "* Exists — All"
  section "Finalizers"
    item "example.com/drain-connections"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/overview/pod-pending">pod-pending</a></summary>

```text
detailTab "Overview"
  section "Details"
    overview: of Pod shop/web-7d9f6c-x2x9k
      field "Node": —
      field "Status": Pending (info)
      field "Slow": (loading)
      field "Broken": (unavailable)
  section "Containers (2)"
    card "app": Unknown
      button "Logs": openPanel
      tab "Details": open
        field "Image": registry.example.com/shop/web:4.2.0
        field "CPU": requests 100m · limit 500m
        field "Memory": requests 128Mi · limit 256Mi
        field "Ports": [8080/TCP http] [19090:9090/UDP]
        field "Probes": [liveness HTTP :8080/healthz] [readiness TCP :8080] [startup exec]
      tab "Environment": 8
      tab "Mounts": 5
    card "metrics": Unknown
      button "Logs": openPanel
      tab "Details": open
        field "Image": registry.example.com/metrics:2
        field "Memory": requests 32Mi · no limit
  section "Labels (0)"
    button "Add label": dialog
    text: No labels.
  section "Annotations (0)"
    button "Add annotation": dialog
    text: No annotations.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/overview/read-only">read-only</a></summary>

```text
detailTab "Overview"
  read-only: Read-only mode is on for test
  section "Details"
    overview: of Deployment shop/web
  section "Labels (1)"
    button "Add label": dialog, disabled Read-only mode is on for test
    table: Key | Value
      row: app | web
        button "Edit": dialog, disabled Read-only mode is on for test
        button "Remove": patch, disabled Read-only mode is on for test, asks Remove the label app?
  section "Annotations (1)"
    button "Add annotation": dialog, disabled Read-only mode is on for test
    table: Key | Value
      row: note | keep
        button "Edit": dialog, disabled Read-only mode is on for test
        button "Remove": patch, disabled Read-only mode is on for test, asks Remove the annotation note?
  section "Tolerations (1)"
    item "a Exists — NoSchedule"
```

</details>

### pdb

[pdb.yaml](../../internal/plugin/ui/builtin/pdb.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/pdb/all-pods">all-pods</a></summary>

```text
detailTab "Budget"
  section "Budget"
    field "Selector": All pods in namespace
    field "Min Available": 2
  section "Health"
    field "Healthy pods": 75% 3 / 4 (ok)
    field "Expected": 4
    field "Healthy": 3
    field "Desired": 2
    field "Disruptions Allowed": 1
  section "Conditions"
    condition "DisruptionAllowed": True, SufficientPods, 2026-12-19T09:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pdb/expressions">expressions</a></summary>

```text
detailTab "Budget"
  section "Budget"
    field "Selector": [app in (api,web)] [!canary]
    field "Min Available": 2
  section "Health"
    field "Healthy pods": 75% 3 / 4 (ok)
    field "Expected": 4
    field "Healthy": 3
    field "Desired": 2
    field "Disruptions Allowed": 1
  section "Conditions"
    condition "DisruptionAllowed": True, SufficientPods, 2026-12-19T09:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pdb/full">full</a></summary>

```text
detailTab "Budget"
  section "Budget"
    field "Selector": [app=web] [tier=frontend]
    field "Min Available": 2
  section "Health"
    field "Healthy pods": 75% 3 / 4 (ok)
    field "Expected": 4
    field "Healthy": 3
    field "Desired": 2
    field "Disruptions Allowed": 1
  section "Conditions"
    condition "DisruptionAllowed": True, SufficientPods, 2026-12-19T09:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pdb/max-unavailable">max-unavailable</a></summary>

```text
detailTab "Budget"
  section "Budget"
    field "Selector": [app=web] [tier=frontend]
    field "Max Unavailable": 25%
  section "Health"
    field "Healthy pods": 75% 3 / 4 (error)
    field "Expected": 4
    field "Healthy": 3
    field "Desired": 2
    field "Disruptions Allowed": 0
  section "Conditions"
    condition "DisruptionAllowed": False, InsufficientPods, 2026-12-20T11:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pdb/no-selector">no-selector</a></summary>

```text
detailTab "Budget"
  section "Budget"
    field "Selector": No pods
    field "Min Available": 2
  section "Health"
    field "Healthy pods": 75% 3 / 4 (ok)
    field "Expected": 4
    field "Healthy": 3
    field "Desired": 2
    field "Disruptions Allowed": 1
  section "Conditions"
    condition "DisruptionAllowed": True, SufficientPods, 2026-12-19T09:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pdb/no-status">no-status</a></summary>

```text
detailTab "Budget"
  section "Budget"
    field "Min Available": —
  section "Health"
    field "Healthy pods": 0% 0 / 0 (error)
    field "Expected": 0
    field "Healthy": 0
    field "Desired": 0
    field "Disruptions Allowed": 0
```

</details>

### pod-diagnosis

[pod-diagnosis.yaml](../../internal/plugin/ui/builtin/pod-diagnosis.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/pod-diagnosis/crash-loop">crash-loop</a></summary>

```text
detailBanner "Diagnosis"
  callout "CrashLoopBackOff: app": error, back-off 5m0s restarting failed container=app
It ended 7 times, last with exit code 1. The container starts and ends again, and the node waits longer each time. The log of its last run says why.
    button "View logs": openPanel
    button "View containers": navigate
    button "View events": navigate
  events: of Pod shop/web-7d9f6c-x2x9k
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pod-diagnosis/deleting">deleting</a></summary>

```text
detailBanner "Diagnosis"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pod-diagnosis/evicted">evicted</a></summary>

```text
detailBanner "Diagnosis"
  callout "Evicted": error, The node was low on resource: memory.
The node was short of what the message names and ended the pod. Its owner has made another one, so this one can be deleted.
    button "View containers": navigate
    button "View events": navigate
  events: of Pod shop/web-7d9f6c-x2x9k
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pod-diagnosis/healthy">healthy</a></summary>

```text
detailBanner "Diagnosis"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pod-diagnosis/image">image</a></summary>

```text
detailBanner "Diagnosis"
  callout "ImagePullBackOff: app": error, Back-off pulling image "registry.example.com/shop/web:9"
The node cannot get the image. Check its name and tag, and that the pod has a pull secret if the registry is private.
    button "View containers": navigate
    button "View events": navigate
  events: of Pod shop/web-7d9f6c-x2x9k
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pod-diagnosis/just-started">just-started</a></summary>

```text
detailBanner "Diagnosis"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pod-diagnosis/not-ready">not-ready</a></summary>

```text
detailBanner "Diagnosis"
  callout "Not ready: app": warn, The container runs, but its readiness probe fails, so no Service sends it anything. The events say what the probe got.
    button "View containers": navigate
    button "View events": navigate
  events: of Pod shop/web-7d9f6c-x2x9k
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pod-diagnosis/out-of-memory">out-of-memory</a></summary>

```text
detailBanner "Diagnosis"
  callout "OOMKilled: app": error, It ended 3 times, last with exit code 137. The container took more memory than its limit, and was ended. Raise the limit, or find what takes the memory.
2 of 3 containers have a problem.
    button "View logs": openPanel
    button "View containers": navigate
    button "View events": navigate
  events: of Pod shop/web-7d9f6c-x2x9k
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pod-diagnosis/stuck">stuck</a></summary>

```text
detailBanner "Diagnosis"
  callout "Containers are not created": warn, The pod has a node, but nothing runs there yet. The events say what it waits for, most often a volume or the network.
    button "View containers": navigate
    button "View events": navigate
  events: of Pod shop/web-7d9f6c-x2x9k
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pod-diagnosis/unschedulable">unschedulable</a></summary>

```text
detailBanner "Diagnosis"
  callout "Unschedulable": warn, 0/6 nodes are available: 3 Insufficient cpu, 3 node(s) had untolerated taint {gpu: true}.
No node takes the pod. The message counts what keeps each one from it: free capacity, taints, selectors or volumes.
    button "View containers": navigate
    button "View events": navigate
  events: of Pod shop/web-7d9f6c-x2x9k
```

</details>

### pods

[pods.yaml](../../internal/plugin/ui/builtin/pods.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/pods/cronjob">cronjob</a></summary>

```text
detailTab "Pods"
  table "Pods of its jobs": Name | Status | Ready | Restarts | Age | Node
    rows: of core.v1.pods
    button "Open": open
  when empty: No pods
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pods/deployment">deployment</a></summary>

```text
detailTab "Pods"
  table "Pods": Name | Status | Ready | Restarts | Age | Node
    rows: of core.v1.pods
    button "Open": open
  when empty: No pods
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pods/expressions">expressions</a></summary>

```text
detailTab "Pods"
  table "Pods": Name | Status | Ready | Restarts | Age | Node
    rows: of core.v1.pods
    button "Open": open
  when empty: No pods
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pods/jobs-pending">jobs-pending</a></summary>

```text
detailTab "Pods"
  table: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pods/no-jobs">no-jobs</a></summary>

```text
detailTab "Pods"
  text: It has no jobs, and so no pods
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pods/no-selector">no-selector</a></summary>

```text
detailTab "Pods"
  text: It selects no pods
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/pods/node">node</a></summary>

```text
detailTab "Pods"
  table "Pods on this node": Name | Status | Ready | Restarts | Age | Namespace
    rows: of core.v1.pods
    button "Open": open
  when empty: No pods
```

</details>

### related

[related.yaml](../../internal/plugin/ui/builtin/related.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/asleep">asleep</a></summary>

```text
detailTab "Related"
  table "Services, scaling and policies": Kind | Name | State | Details
    row: Service | asleep | ClusterIP | [80/TCP]
    row: PodDisruptionBudget | every-pod | 5 of 7 healthy (error) | [0 disruptions allowed]
    row: NetworkPolicy | default-deny | — | [restricts ingress] [restricts egress]
    row: NetworkPolicy | all-but-databases | — | [restricts ingress]
  related: of Deployment shop/asleep
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/autoscaler">autoscaler</a></summary>

```text
detailTab "Related"
  table "Workloads": Kind | Name | State
    row: Deployment | web | 3/4 (info)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/autoscaler-of-a-custom-resource">autoscaler-of-a-custom-resource</a></summary>

```text
detailTab "Related"
  table "Workloads": Kind | Name | State
    row: Rollout | web {Kind Rollout is not served by this cluster} | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/autoscaler-of-nothing">autoscaler-of-nothing</a></summary>

```text
detailTab "Related"
  table "Workloads": Kind | Name | State
    row: Deployment | gone | Missing (error)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/budget">budget</a></summary>

```text
detailTab "Related"
  table "Workloads": Kind | Name | State
    row: Deployment | web | 3/4 (info)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/budget-of-every-pod">budget-of-every-pod</a></summary>

```text
detailTab "Related"
  table "Workloads": Kind | Name | State
    row: Deployment | web | 3/4 (info)
    row: Deployment | asleep | 0/0 (ok)
    row: StatefulSet | db | 1/2 (warn)
    row: DaemonSet | agent | 3/3 (ok)
    row: ReplicaSet | lone | 0/1 (warn)
    row: Pod | toolbox | ImagePullBackOff (error)
    row: Job | backup-29 | 1 pod
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/cronjob">cronjob</a></summary>

```text
detailTab "Related"
  table "Services, scaling and policies": Kind | Name | State | Details
    row: PodDisruptionBudget | every-pod | 5 of 7 healthy (error) | [0 disruptions allowed]
    row: NetworkPolicy | default-deny | — | [restricts ingress] [restricts egress]
    row: NetworkPolicy | all-but-databases | — | [restricts ingress]
  related: of CronJob shop/backup
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/custom">custom</a></summary>

```text
detailTab "Related"
  related: of Widget shop/gadget
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/deployment">deployment</a></summary>

```text
detailTab "Related"
  table "Services, scaling and policies": Kind | Name | State | Details
    row: Service | web | LoadBalancer | [80:30080/TCP] [53/UDP]
    row: Service | web-old | ClusterIP | [80/TCP] [by a label that its template lacks]
    row: Ingress | shop | — | [shop.example.com] [admin.example.com]
    row: Ingress | the-rest | — | [any host]
    row: HTTPRoute | www | — | [www.example.com] [example.com]
    row: HorizontalPodAutoscaler | web | Active (ok) | [4 replicas] [2 to 10]
    row: PodDisruptionBudget | web | 3 of 4 healthy (ok) | [1 disruption allowed]
    row: PodDisruptionBudget | every-pod | 5 of 7 healthy (error) | [0 disruptions allowed]
    row: NetworkPolicy | default-deny | — | [restricts ingress] [restricts egress]
    row: NetworkPolicy | all-but-databases | — | [restricts ingress]
  related: of Deployment shop/web
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/forbidden">forbidden</a></summary>

```text
detailTab "Related"
  table "Services, scaling and policies": Kind | Name | State | Details
    row: HorizontalPodAutoscaler | web | Active (ok) | [4 replicas] [2 to 10]
    row: PodDisruptionBudget | web | 3 of 4 healthy (ok) | [1 disruption allowed]
    row: PodDisruptionBudget | every-pod | 5 of 7 healthy (error) | [0 disruptions allowed]
    row: NetworkPolicy | default-deny | — | [restricts ingress] [restricts egress]
    row: NetworkPolicy | all-but-databases | — | [restricts ingress]
  text: What selects some pods by a label that the template lacks may be missing.
  related: of Deployment shop/web
  note: pods are missing: Not permitted: list on core.v1.pods
  note: services are missing: Not permitted: list on core.v1.services
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/forbidden-pod">forbidden-pod</a></summary>

```text
detailTab "Related"
  table "Services, scaling and policies": Kind | Name | State | Details
    row: NetworkPolicy | default-deny | — | [restricts ingress] [restricts egress]
    row: NetworkPolicy | all-but-databases | — | [restricts ingress]
  text: Its ReplicaSet cannot be read, so the autoscaler of its Deployment may be missing.
  note: poddisruptionbudgets are missing: Not permitted: list on policy.v1.poddisruptionbudgets
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/forbidden-service">forbidden-service</a></summary>

```text
detailTab "Related"
  table "Ingresses and routes": Kind | Name | State | Details
    row: HTTPRoute | www | — | [www.example.com] [example.com]
  table "Workloads": Kind | Name | State
  empty: None found, but not all could be read
  related: of Service shop/web
  note: ingresses are missing: Not permitted: list on networking.k8s.io.v1.ingresses
  note: deployments are missing: Not permitted: list on apps.v1.deployments
  note: pods are missing: Not permitted: list on core.v1.pods
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/loading">loading</a></summary>

```text
detailTab "Related"
  table: loading
  related: of Deployment shop/web
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/nothing">nothing</a></summary>

```text
detailTab "Related"
  table "Services, scaling and policies": Kind | Name | State | Details
  empty: No Service, autoscaler, disruption budget or network policy is about it
  related: of Deployment quiet/web
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/pod">pod</a></summary>

```text
detailTab "Related"
  table "Services, scaling and policies": Kind | Name | State | Details
    row: Service | web | LoadBalancer | [80:30080/TCP] [53/UDP]
    row: Ingress | shop | — | [shop.example.com] [admin.example.com]
    row: Ingress | the-rest | — | [any host]
    row: HTTPRoute | www | — | [www.example.com] [example.com]
    row: HorizontalPodAutoscaler | web | Active (ok) | [4 replicas] [2 to 10]
    row: PodDisruptionBudget | web | 3 of 4 healthy (ok) | [1 disruption allowed]
    row: PodDisruptionBudget | every-pod | 5 of 7 healthy (error) | [0 disruptions allowed]
    row: NetworkPolicy | default-deny | — | [restricts ingress] [restricts egress]
    row: NetworkPolicy | all-but-databases | — | [restricts ingress]
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/pod-bare">pod-bare</a></summary>

```text
detailTab "Related"
  table "Services, scaling and policies": Kind | Name | State | Details
    row: PodDisruptionBudget | every-pod | 5 of 7 healthy (error) | [0 disruptions allowed]
    row: NetworkPolicy | default-deny | — | [restricts ingress] [restricts egress]
    row: NetworkPolicy | all-but-databases | — | [restricts ingress]
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/service">service</a></summary>

```text
detailTab "Related"
  table "Ingresses and routes": Kind | Name | State | Details
    row: Ingress | shop | — | [shop.example.com] [admin.example.com]
    row: Ingress | the-rest | — | [any host]
    row: HTTPRoute | www | — | [www.example.com] [example.com]
  table "Workloads": Kind | Name | State
    row: Deployment | web | 3/4 (info)
  related: of Service shop/web
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/service-no-selector">service-no-selector</a></summary>

```text
detailTab "Related"
  table "Ingresses and routes": Kind | Name | State | Details
  empty: No Ingress or HTTPRoute of this namespace leads to it
  table "Workloads": Kind | Name | State
  empty: It selects no pods
  related: of Service shop/without-selector
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/service-of-one-pod">service-of-one-pod</a></summary>

```text
detailTab "Related"
  table "Ingresses and routes": Kind | Name | State | Details
  empty: No Ingress or HTTPRoute of this namespace leads to it
  table "Workloads": Kind | Name | State
    row: StatefulSet | db | 1 pod
  related: of Service shop/db-primary
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/service-takes-nothing">service-takes-nothing</a></summary>

```text
detailTab "Related"
  table "Ingresses and routes": Kind | Name | State | Details
  empty: No Ingress or HTTPRoute of this namespace leads to it
  table "Workloads": Kind | Name | State
  empty: No workload and no pod has the labels that it selects
  related: of Service shop/lost
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/related/statefulset">statefulset</a></summary>

```text
detailTab "Related"
  table "Services, scaling and policies": Kind | Name | State | Details
    row: Service | db-0 | ClusterIP | [5432/TCP] [by a label that its template lacks]
    row: Service | db | ClusterIP | —
    row: HorizontalPodAutoscaler | db | FailedGetResourceMetric (error) | [1 replica] [1 to 5]
    row: PodDisruptionBudget | every-pod | 5 of 7 healthy (error) | [0 disruptions allowed]
    row: NetworkPolicy | default-deny | — | [restricts ingress] [restricts egress]
    row: NetworkPolicy | databases | — | [restricts ingress]
  related: of StatefulSet shop/db
```

</details>

### resourcequota

[resourcequota.yaml](../../internal/plugin/ui/builtin/resourcequota.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/resourcequota/full">full</a></summary>

```text
detailTab "Usage"
  field "Scopes": [NotTerminating] [PriorityClass in (high)]
  table "Usage": Resource | Used | Hard | Usage
    row: limits.cpu | 2 | 8 | 25% 25% (ok)
    row: persistentvolumeclaims | 0 | 10 | 0% 0% (ok)
    row: pods | 12 | 50 | 24% 24% (ok)
    row: requests.cpu | 3800m | 4 | 95% 95% (ok)
    row: requests.memory | 12Gi | 16Gi | 75% 75% (ok)
    row: services.loadbalancers | 0 | 0 | 0% — (ok)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/resourcequota/no-status">no-status</a></summary>

```text
detailTab "Usage"
  text: No usage reported yet
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/resourcequota/scope-expressions">scope-expressions</a></summary>

```text
detailTab "Usage"
  field "Scopes": [PriorityClass in (high,urgent)] [!Terminating] [BestEffort]
  table "Usage": Resource | Used | Hard | Usage
    row: limits.cpu | 2 | 8 | 25% 25% (ok)
    row: persistentvolumeclaims | 0 | 10 | 0% 0% (ok)
    row: pods | 12 | 50 | 24% 24% (ok)
    row: requests.cpu | 3800m | 4 | 95% 95% (ok)
    row: requests.memory | 12Gi | 16Gi | 75% 75% (ok)
    row: services.loadbalancers | 0 | 0 | 0% — (ok)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/resourcequota/scope-operator">scope-operator</a></summary>

```text
detailTab "Usage"
  field "Scopes": [Exists]
  table "Usage": Resource | Used | Hard | Usage
    row: count/widgets.example.com | 0 | 5k | 0% 0% (ok)
    row: pods | 12 | 10 | 100% 120% (ok)
    row: requests.storage | 250M | 1,000 | 100% 25000000% (ok)
```

</details>

### rules

[rules.yaml](../../internal/plugin/ui/builtin/rules.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/rules/full">full</a></summary>

```text
detailTab "Rules"
  table: API Groups | Resources | Verbs | Resource Names
    row: "" | pods, pods/log | get, list, watch | *
    row: "", apps | secrets, deployments | get, update | web-tls, web
    row: * | * | * | *
    row: — | URLs: /metrics, /healthz/* | get | —
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/rules/none">none</a></summary>

```text
detailTab "Rules"
  table: API Groups | Resources | Verbs | Resource Names
  empty: No rules
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/rules/urls-only">urls-only</a></summary>

```text
detailTab "Rules"
  table: API Groups | Resources | Verbs | Resource Names
    row: — | URLs: * | * | —
```

</details>

### sc-parameters

[sc-parameters.yaml](../../internal/plugin/ui/builtin/sc-parameters.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/sc-parameters/full">full</a></summary>

```text
detailTab "Parameters"
  table: Parameter | Value
    row: csi.storage.k8s.io/fstype | ext4
    row: encrypted | true
    row: iops | 3000
    row: kmsKeyId | arn:aws:kms:eu-west-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab
    row: throughput | 125
    row: type | gp3
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/sc-parameters/none">none</a></summary>

```text
detailTab "Parameters"
  table: Parameter | Value
  empty: No parameters
```

</details>

### secret

[secret.yaml](../../internal/plugin/ui/builtin/secret.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/secret/empty">empty</a></summary>

```text
detailTab "Data"
  field "Type": Opaque
  text: No data
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/secret/full">full</a></summary>

```text
detailTab "Data"
  field "Type": kubernetes.io/tls
  section "Data (3 keys)"
    text: Values are read from the cluster when revealed
    field "ca.crt": •••
    field "tls.crt": •••
    field "tls.key": •••
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/secret/helm-release">helm-release</a></summary>

```text
detailTab "Data"
  field "Type": helm.sh/release.v1
  section "Data (1 key)"
    text: Values are read from the cluster when revealed
    field "release": •••
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/secret/no-type">no-type</a></summary>

```text
detailTab "Data"
  field "Type": Opaque
  section "Data (3 keys)"
    text: Values are read from the cluster when revealed
    field "ca.crt": •••
    field "tls.crt": •••
    field "tls.key": •••
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/secret/one-key">one-key</a></summary>

```text
detailTab "Data"
  field "Type": kubernetes.io/tls
  section "Data (1 key)"
    text: Values are read from the cluster when revealed
    field "tls.key": •••
```

</details>

### service

[service.yaml](../../internal/plugin/ui/builtin/service.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/service/external-name">external-name</a></summary>

```text
detailTab "Endpoints"
  field "Selector": No selector
  section "Endpoints"
    empty: No endpoints
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/service/full">full</a></summary>

```text
detailTab "Endpoints"
  field "Selector": app=web tier=front
  table "Ports": Name | Port | Protocol | Target
    row: http | 8080 | TCP | http
      button "Forward port 8080": openPanel
    row: metrics | 9090 | TCP | 9090
      button "Forward port 9090": openPanel
    row: — | 53 | UDP | —
      button "Forward port 53": openPanel
  section "Endpoints"
    item "web-7d4b9c-abcde": 10.0.0.4
    item "10.0.0.9": 10.0.0.9
    item "web-7d4b9c-fghij": 10.0.1.4
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/service/loading">loading</a></summary>

```text
detailTab "Endpoints"
  field "Selector": app=web tier=front
  table "Ports": Name | Port | Protocol | Target
    row: http | 8080 | TCP | http
      button "Forward port 8080": openPanel
    row: metrics | 9090 | TCP | 9090
      button "Forward port 9090": openPanel
    row: — | 53 | UDP | —
      button "Forward port 53": openPanel
  section "Endpoints"
    list: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/service/no-forwards">no-forwards</a></summary>

```text
detailTab "Endpoints"
  field "Selector": app=web tier=front
  table "Ports": Name | Port | Protocol | Target
    row: http | 8080 | TCP | http
    row: metrics | 9090 | TCP | 9090
    row: — | 53 | UDP | —
  section "Endpoints"
    empty: No endpoints
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/service/no-spec">no-spec</a></summary>

```text
detailTab "Endpoints"
  field "Selector": No selector
  section "Endpoints"
    list: error: data source endpoints failed: Not permitted: get on core.v1.endpoints
```

</details>

### serviceaccount

[serviceaccount.yaml](../../internal/plugin/ui/builtin/serviceaccount.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/serviceaccount/full">full</a></summary>

```text
detailTab "Token & Secrets"
  field "Automount Token": Enabled (ok)
  table "Secrets": Name
    row: deployer-token-x7k2p
  table "Image Pull Secrets": Name
    row: registry-login
    row: mirror-login
  table "Associated Bindings (this namespace)": Kind | Name
    row: RoleBinding | deploy
  table "Associated Bindings (whole cluster)": Kind | Name
    row: ClusterRoleBinding | read-nodes
    row: ClusterRoleBinding | metrics
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/serviceaccount/loading">loading</a></summary>

```text
detailTab "Token & Secrets"
  field "Automount Token": Enabled (ok)
  table "Secrets": Name
    row: deployer-token-x7k2p
  table "Image Pull Secrets": Name
    row: registry-login
    row: mirror-login
  table: loading
  table: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/serviceaccount/not-known">not-known</a></summary>

```text
detailTab "Token & Secrets"
  field "Automount Token": Enabled (ok)
  table "Secrets": Name
    row: deployer-token-x7k2p
  table "Image Pull Secrets": Name
    row: registry-login
    row: mirror-login
  table "Associated Bindings (this namespace)": Kind | Name
  empty: None found, but not all could be read
  table: error: data source clusterRoleBindings failed: Not permitted: list on rbac.authorization.k8s.io.v1.clusterrolebindings
  note: Only 20000 of the 35000 rolebindings were searched.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/serviceaccount/nothing">nothing</a></summary>

```text
detailTab "Token & Secrets"
  field "Automount Token": Disabled (error)
  table "Secrets": Name
  empty: No secrets
  table "Image Pull Secrets": Name
  empty: No image pull secrets
  table "Associated Bindings (this namespace)": Kind | Name
  empty: No bindings in this namespace
  table "Associated Bindings (whole cluster)": Kind | Name
  empty: No bindings for the whole cluster
```

</details>

### warnings

[warnings.yaml](../../internal/plugin/ui/builtin/warnings.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/warnings/none">none</a></summary>

```text
detailBanner "Warnings"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/warnings/one">one</a></summary>

```text
detailBanner "Warnings"
  callout "A condition of the object says that something is wrong": warn, DiskPressure: kubelet has disk pressure
    button "View events": navigate
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/warnings/widget">widget</a></summary>

```text
detailBanner "Warnings"
  callout "2 conditions of the object say that something is wrong": warn, Ready: There is no paint left
Stalled: no reason is given
    button "View events": navigate
```

</details>

### webhooks

[webhooks.yaml](../../internal/plugin/ui/builtin/webhooks.yaml)

<details><summary><a href="../../testdata/ui-conformance/models/klados/webhooks/bare">bare</a></summary>

```text
detailTab "Webhooks"
  card "webhook-0"
    field "CA Bundle": Not set
    table "Match Rules": Operations | API Groups | Resources | Scope
    empty: No rules: this webhook is never called.
  card "no-config.example.com": Maybe
    field "Service": guard/guard-webhook
    field "CA Bundle": Not set
    field "Timeout": 0s
    table "Match Rules": Operations | API Groups | Resources | Scope
      row: — | — | — | *
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/webhooks/full">full</a></summary>

```text
detailTab "Webhooks"
  card "pods.guard.example.com": Fail (error)
    field "Service": guard/guard-webhook:8443/validate-pods
    field "CA Bundle": Present
    field "Side Effects": None
    field "Timeout": 10s
    field "Namespace Selector": [guard=on] [kubernetes.io/metadata.name notin (guard,kube-system)]
    field "Object Selector": [tier=frontend]
    table "Match Rules": Operations | API Groups | Resources | Scope
      row: [CREATE] [UPDATE] | "" | pods, pods/ephemeralcontainers | Namespaced
      row: [*] | apps, "" | * | *
    table "Match Conditions": Name | Expression
      row: exclude-kubelet-requests | !('system:nodes' in request.userInfo.groups)
      row: only-with-owner | has(object.metadata.ownerReferences) && object.metadata.ownerReferences.exists(o, o.controller == true)
  card "audit.guard.example.com": Ignore (warn)
    field "URL": https://audit.example.com:9443/admission/v1/some/rather/long/path?cluster=production-eu-west-1
    field "CA Bundle": Not set
    field "Side Effects": NoneOnDryRun
    table "Match Rules": Operations | API Groups | Resources | Scope
      row: [DELETE] | * | */* | *
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/klados/webhooks/none">none</a></summary>

```text
detailTab "Webhooks"
  empty: No webhooks defined.
```

</details>

## Elements and states

Models written by hand, for what no template above shows.

<details><summary><a href="../../testdata/ui-conformance/render/actions">actions</a></summary>

```text
detailTab "Actions"
  button "Suspend": patch, asks Suspend apps?
  button "Delete release": delete, asks Delete?
  button "Reconcile now": patch
  button "Open source": open
  button "Sync": patch, disabled Read-only mode is on for prod
  button "Remove": delete, disabled Two apps use it
  button "Documentation": external
  button "Rotate the credentials of every database that this application has ever connected to": command
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/bidi">bidi</a></summary>

```text
detailTab
  section "الشهادة": وصف قصير للقسم
    text: انتهت صلاحية الشهادة web-tls في 1 ديسمبر.
    field "الحالة": جاهز (ok)
    field "Owner": فريق المتجر (shop-team)
    field "Name": web-tls-‮reversed
  note: Content was cut at 512 KiB
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/callout">callout</a></summary>

```text
detailTab
  callout "Note": Runs on every node.
  callout "Paused": neutral, The secret web-tls was not found in namespace shop.
  callout "Healthy": ok, The secret web-tls was not found in namespace shop.
  callout "Expires soon": warn, The secret web-tls was not found in namespace shop.
  callout "Not ready": error, The secret web-tls was not found in namespace shop.
    button "Events": navigate
  callout "Rolling out": info, The secret web-tls was not found in namespace shop.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/cards">cards</a></summary>

```text
detailTab
  card "web": nginx:1.27, Running (ok)
    field "Port": 8080
    field "CPU": 40% (ok)
  card "proxy": nginx:1.27, Running (ok)
    field "Port": 8080
    field "CPU": 40% (ok)
  card "sidecar": nginx:1.27, Running (ok)
    field "Port": 8080
    field "CPU": 40% (ok)
  more: 2
  section "Related"
    card "shop"
      button "Open shop": open
      button "Copy name": copy
    card "Dashboard"
      button "Dashboard": external
    card "Bad"
      button "Bad": external
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/chart">chart</a></summary>

```text
detailTab
  chart: line, auto, 1h
    series "CPU web": 4 points
    series "CPU sidecar": 4 points
  chart: area, bytes, 1h
    series "Memory": 3 points
  chart: stackedArea, count
    series "Ready": 3 points
    series "Failed": 3 points
    series "Queries": 0 points, unavailable: klados found no Prometheus on this cluster. Its address can be given in the cluster's settings
    series "Broken": 0 points, error: ui/tab.yaml:8:37: Prometheus refuses the query: 1:3: parse error
    series "Slow": 0 points, loading
  chart: bar, ratio
    series "Errors": 3 points
    series "Errors": 1 point
  chart
    series "Nothing": 0 points
  chart
    series "Waits": 0 points, loading
  chart
    series "Alone": 0 points, error: no such key: spec
  section "Several lines"
    chart: count
      series "Requests pod-00": 2 points
      series "Requests pod-01": 2 points
      series "Requests pod-02": 2 points
      series "Requests pod-03": 2 points
      series "Requests pod-04": 2 points
      series "Requests pod-05": 2 points
      series "Requests pod-06": 2 points
      series "Requests pod-07": 2 points
      series "Requests pod-08": 2 points
      series "Requests pod-09": 2 points
      series "Requests pod-10": 2 points
      series "Requests pod-11": 2 points
      series "Requests pod-12": 2 points
      series "Requests pod-13": 2 points
      series "Requests pod-14": 2 points
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/code">code</a></summary>

```text
detailTab
  code: yaml
    | apiVersion: v1
    | kind: ConfigMap
    | metadata:
    |   name: app # the app's
    | data:
    |   replicas: 3
    |   debug: true
    |   greeting: "hello: world"
    |   script: |
    |     echo hi
  code: json
    | {
    |   "port": 8080,
    |   "tls": null,
    |   "host": "x"
    | }
  code: shell
    | #!/bin/sh
    | # wait
    | for i in 1 2 3; do
    |   curl -s "http://localhost:$i"
    | done
  code: yaml
  code: yaml
  code
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/columns">columns</a></summary>

```text
detailTab
  section "Spec"
    text: Wide
  section "Status"
    text: Narrow
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/conditions">conditions</a></summary>

```text
detailTab "Conditions"
  condition "Available": True, MinimumReplicasAvailable, Deployment has minimum availability., 2026-12-18T12:00:00Z
  condition "Progressing": False, ProgressDeadlineExceeded, ReplicaSet "web-7d9c5b6f8" has timed out progressing., 2026-12-20T11:58:00Z
  condition "Stalled": Unknown
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/diff">diff</a></summary>

```text
detailTab
  diff
    before
      | spec:
      |   key0: 0
      |   key1: 1
      |   key2: 2
      |   key3: 3
      |   key4: 4
      |   key5: 5
      |   key6: 6
      |   key7: 7
      |   key8: 8
      |   key9: 9
      |   key10: 10
      |   key11: 11
      |   key12: 12
      |   key13: 13
      |   key14: 14
      |   key15: 15
      |   key16: 16
      |   key17: 17
      |   key18: 18
      |   key19: 19
      |   image: app:1
      |   end: 1
    after
      | spec:
      |   key0: 0
      |   key1: 1
      |   key2: 2
      |   key3: 3
      |   key4: 4
      |   key5: 5
      |   key6: 6
      |   key7: 7
      |   key8: 8
      |   key9: 9
      |   key10: 10
      |   key11: 11
      |   key12: 12
      |   key13: 13
      |   key14: 14
      |   key15: 15
      |   key16: 16
      |   key17: 17
      |   key18: 18
      |   key19: 19
      |   image: app:2
      |   extra: true
      |   end: 1
  diff: Last applied → Live
    before
      | a: 1
      | b: 2
    after
      | a: 1
  diff
    before
      | same
    after
      | same
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/empty-state">empty-state</a></summary>

```text
detailTab
  empty "Nothing is failing": Checked 12 Kustomizations.
    button "Check again": refresh
  empty: No listeners
  empty "No rules"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/fields">fields</a></summary>

```text
detailTab
  section "Details"
    field "Status": Running (ok)
    field "Node": worker-a, Where the pod runs
    field "Pod IP": 10.0.0.12 {IPv4}
    field "Started": 2026-12-17T12:00:00Z
    field "QoS": —
    field "Usage": (loading)
    field "Owner": (error: ui/tab.yaml:12:9: no such key)
    field "Score": (unavailable: plugin scorer is disabled)
    field "Phase": Issuing (info) (out of date)
    field "Status": a second field of that name
    field "Image": registry.example.com/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb@sha256:0f3c
    field "Docs": <https://example.com/docs/pods>
    field "Bad link": click me
  section "Update strategy"
    field "Status": Running (ok)
    field "Node": worker-a, Where the pod runs
    field "Pod IP": 10.0.0.12 {IPv4}
    field "Started": 2026-12-17T12:00:00Z
    field "QoS": —
    field "Image": registry.example.com/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb@sha256:0f3c
  field "Status": Running (ok)
  field "Node": worker-a, Where the pod runs
  field "Pod IP": 10.0.0.12 {IPv4}
  field "Started": 2026-12-17T12:00:00Z
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/host-down">host-down</a></summary>

```text
detailTab
  metadata: of core.v1.pods shop/web-1
  events: of core.v1.pods shop/web-1
  terminal: of core.v1.pods shop/db-0
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/host-events">host-events</a></summary>

```text
detailTab
  events: of core.v1.pods shop/web-1
  events: of core.v1.pods shop/web-1
  events: of core.v1.pods shop/db-0
  events: of core.v1.pods shop/db-1
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/host-forbidden">host-forbidden</a></summary>

```text
detailTab
  metadata: of core.v1.pods shop/web-1
  logs: of core.v1.pods shop/web-1
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/host-loading">host-loading</a></summary>

```text
detailTab
  metadata: of core.v1.pods shop/web-1
  yaml: of core.v1.pods shop/web-1
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/host-logs">host-logs</a></summary>

```text
detailTab
  logs: of core.v1.pods shop/web-1, app
  logs: of 
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/host-missing">host-missing</a></summary>

```text
detailTab
  events: of core.v1.pods shop/gone
  logs: of core.v1.pods shop/gone
  terminal: of core.v1.pods shop/gone
  yaml: of core.v1.pods shop/gone
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/host-object">host-object</a></summary>

```text
detailTab
  section "Pod"
    metadata: of core.v1.pods shop/web-1
    related: of core.v1.pods shop/web-1
  yaml: of core.v1.pods shop/web-1
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/host-owned">host-owned</a></summary>

```text
detailTab
  related: of apps.v1.deployments shop/web
  metadata: of apps.v1.deployments shop/web
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/host-refused">host-refused</a></summary>

```text
detailTab
  logs: of core.v1.pods shop/web-1
  logs: of 
  terminal: of core.v1.pods shop/web-1
  events: of core.v1.pods shop/db-0
  yaml: of core.v1.secrets shop/db
  related: of core.v1.pods shop/db-0
  metadata: of core.v1.pods shop/db-0
  code
  yaml: of example.com.v1.widgets shop/x
  yaml: of core.v1.pods shop/web-1
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/host-terminal">host-terminal</a></summary>

```text
detailTab
  terminal: of core.v1.pods shop/web-1, app
  terminal: of core.v1.pods shop/web-1
  terminal: of core.v1.pods shop/web-1
  terminal: of core.v1.pods shop/web-1
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/host-yaml">host-yaml</a></summary>

```text
detailTab
  yaml: of core.v1.configmaps shop/app
  yaml: of core.v1.configmaps shop/app
  yaml: of core.v1.secrets shop/db
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/list">list</a></summary>

```text
detailTab "List"
  item "apps": Applied revision main@sha1:4f2c9e1a, Ready (ok), 2026-12-20T11:58:00Z
    button "Sync": patch
    button "Suspend": patch
    button "Delete": delete
  item "A title that is long enough to need more than one line in the narrow places this block is made for"
    button "Events": navigate
  item "monitoring": Suspended, (loading)
  more: 12
  empty: No failing kustomization
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/markdown">markdown</a></summary>

```text
detailTab
  section "About"
    text: Certificate expired The certificate is no longer valid. Renew it with cmctl renew web-tls. What to check The issuer is ready The DNS name resolves shop.example.com See the documentation, https://bank.example.comor this. <img src=x onerror=alert(1)> stays text renewBefore: 360h # 15 days
 Renewal starts by itself. Severity After warning 21 days critical 7 days the third The logo cert-manager stands here, this one does not.
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/paged-table">paged-table</a></summary>

```text
detailTab "Paged table"
  table "Inventory (3,412)": Name | State | Pruned
    page: rows 101 to 104 of 3412
    row: web-100 | Ready (ok) | Pruned
      button "Copy": copy
    row: web-101 | Ready (ok) | Pruned
      button "Copy": copy
    row: web-102 | Failed (error) | Pruned
      button "Copy": copy
      text: Applied by the last reconciliation
    row: web-103 | Ready (ok) | Pruned
      button "Copy": copy
  table "Nothing found": Name | State | Pruned
  empty: Nothing is applied
  table "Nothing there": Name | State | Pruned
  empty: Nothing is applied
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/sections">sections</a></summary>

```text
detailTab
  text: Before the sections
  section "Spec": What was asked for.
    button "Reload": refresh
    text: Outer
    section "Template"
      text: Open from the start
    section "Raw": collapsed
      text: Not in sight
  section
    text: A section without a title
  text: In a group
  text: And this, aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/states-error">states-error</a></summary>

```text
detailTab
  text: error: ui/tab.yaml:3:5: no such overload
  markdown: error: ui/tab.yaml:4:5: no such overload
  callout: error: ui/tab.yaml:5:5: no such overload
  emptyState: error: ui/tab.yaml:6:5: no such overload
  fields: error: ui/tab.yaml:7:5: no such overload
  stats: error: ui/tab.yaml:8:5: no such overload
  code: error: ui/tab.yaml:9:5: no such overload
  diff: error: ui/tab.yaml:10:5: no such overload
  section: error: ui/tab.yaml:11:5: no such overload
  group: error: ui/tab.yaml:12:5: no such overload
  tabs: error: ui/tab.yaml:13:5: no such overload
  columns: error: ui/tab.yaml:14:5: no such overload
  grid: error: ui/tab.yaml:15:5: no such overload
  card: error: ui/tab.yaml:16:5: no such overload
  repeat: error: ui/tab.yaml:17:5: no such overload
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/states-pending">states-pending</a></summary>

```text
detailTab
  text: loading
  markdown: loading
  callout: loading
  emptyState: loading
  fields: loading
  stats: loading
  code: loading
  diff: loading
  section: loading
  group: loading
  tabs: loading
  columns: loading
  grid: loading
  card: loading
  repeat: loading
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/states-unavailable">states-unavailable</a></summary>

```text
detailTab
  text: unavailable: plugin cert-manager-ui is disabled
  markdown: unavailable: plugin cert-manager-ui is disabled
  callout: unavailable: plugin cert-manager-ui is disabled
  emptyState: unavailable: plugin cert-manager-ui is disabled
  fields: unavailable: plugin cert-manager-ui is disabled
  stats: unavailable: plugin cert-manager-ui is disabled
  code: unavailable: plugin cert-manager-ui is disabled
  diff: unavailable: plugin cert-manager-ui is disabled
  section: unavailable: plugin cert-manager-ui is disabled
  group: unavailable: plugin cert-manager-ui is disabled
  tabs: unavailable: plugin cert-manager-ui is disabled
  columns: unavailable: plugin cert-manager-ui is disabled
  grid: unavailable: plugin cert-manager-ui is disabled
  card: unavailable: plugin cert-manager-ui is disabled
  repeat: unavailable: plugin cert-manager-ui is disabled
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/stats">stats</a></summary>

```text
detailTab
  section "Replicas"
    field "Ready": 2, of 4, warn
    field "Failed": 1, error
      button "Show failed": navigate
    field "Paused": No
      button "Pause": dialog, disabled Nothing to pause
    field "CPU": 120m
    field "Memory": (loading)
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/steps">steps</a></summary>

```text
detailTab "Steps"
  step "Pre-sync": done, 2 hooks ran
  step "Migrate the database": skipped
  step "Sync": current, 14 of 20 resources
  step "Post-sync": pending
  step "Weight 20%": done
  step "Analysis": failed, error-rate is 7%, the limit is 5%
  step "Weight 100%": pending
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/table">table</a></summary>

```text
detailTab "Table"
  table "Pods (340)": Name | Phase | Restarts | Memory | Age | Node, Counted by the plugin a minute ago
    row: checkout-6d5f | Running (ok) | 0 | 120 MiB | 2026-12-20T09:00:00Z | node of checkout-6d5f
      button "Open": open
      button "Restart": delete
      button "Logs": openPanel
      button "Debug": command
      field "Image": shop/checkout:1.4
      field "IP": 10.0.3.7
    row: an-extraordinarily-long-pod-name-that-a-controller-made-up-7d9c5b6f8-x2x4z | CrashLoopBackOff (error) | 14 | 1.4 GiB | 2026-12-20T11:55:00Z | node of an-extraordinarily-long-pod-name-that-a-controller-made-up-7d9c5b6f8-x2x4z
      button "Restart": delete, disabled Read-only mode is on for prod
    row: (loading) | (error: ui/tab.yaml:12:9: no such key: phase) | — | (unavailable: plugin scorer is disabled) | 2026-12-18T12:00:00Z | x
    button "Restart": delete
  table "Backups": Name
  empty "No backup yet": Velero makes one every night.
    button "Back up now": command
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/tabs">tabs</a></summary>

```text
detailTab
  tab "HTTP": 2, open
    text: Two routes
  tab "TCP"
  tab "TLS"
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/timeline">timeline</a></summary>

```text
detailTab "Timeline"
  entry "Upgrade to 1.8.2 failed": 2026-12-20T11:40:00Z, Timed out waiting for the condition
The release was rolled back., error
  entry "checkout-1.8.1": 2026-12-19T12:00:00Z, ok
  entry "Installed": 2026-11-20T12:00:00Z
  more: 3
```

</details>

<details><summary><a href="../../testdata/ui-conformance/render/view-table">view-table</a></summary>

```text
detailTab "View-table"
  table "Nodes": Name | Ready | Taints | Memory | Age
    rows: of core.v1.nodes
    button "Cordon": patch
    button "Drain": command
    button "Debug": command
    button "Cordon": patch
    button "Open": open
  when empty: No nodes
```

</details>
