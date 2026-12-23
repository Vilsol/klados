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
  field "Revision": —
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
    node "XDatabase/orders-7k2pq": Creating (warn)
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
    row: Role | (error: ui/trace.yaml:25:38: refOf: a reference needs a kind and a name)
  button "Pause": patch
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
    picture: error: ui/node.yaml:21:20: data source profile failed: profile timed out after 2s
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
        row: dedicated (error) | [NoSchedule] | 1.00
        row: node.kubernetes.io/unreachable (error) | [NoExecute] [NoSchedule] | 1.00
```

</details>

<details><summary><a href="../../testdata/ui-conformance/models/node-annotator/node-annotator-cluster-health/dialog-failed">dialog-failed</a></summary>

```text
command "Cluster Node Health"
  dialog "Cluster Node Health"
    field "Nodes Ready": (error: ui/cluster-health.yaml:25:24: data source health failed: k8s.list nodes: forbidden)
    field "Unique Taint Keys": (error: ui/cluster-health.yaml:28:32: data source health failed: k8s.list nodes: forbidden)
    field "Cluster": test
    section "Nodes"
      table: Name | Readiness | Taints
        rows: of core.v1.nodes
        button "Open": open
      when empty: Nothing to show
    section: error: ui/cluster-health.yaml:47:16: data source health failed: k8s.list nodes: forbidden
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
  field "Load now": (error: ui/node-usage.yaml:24:46: ui/node-usage.yaml:10:27: Prometheus refuses the query: 1:5: parse error)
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
  section "Needs attention"
    field "Nodes not ready": 1, error
      button "Nodes that are not ready": navigate
    field "Pods with a problem": 10, error
      button "Pods with a problem": navigate
    field "Deployments not ready": 2, warn
      button "Deployments that are not ready": navigate
    field "Jobs that failed": 1, warn
      button "Jobs that failed": navigate
    field "Volume claims not bound": 1, warn
      button "Volume claims that are not bound": navigate
    field "Warnings in the last hour": 21, warn
      button "Warnings": navigate
  section "Workloads"
    field "Pods": 1,234, 1,200 running
      button "Pods": navigate
    field "Deployments": 58, 56 ready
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
  section "Needs attention"
    field "Nodes not ready": (loading), error
      button "Nodes that are not ready": navigate
    field "Pods with a problem": (loading), error
      button "Pods with a problem": navigate, disabled, loading
    field "Deployments not ready": (loading), warn
      button "Deployments that are not ready": navigate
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
  field "Snapshot Classes": (error: csi-capabilities.yaml:27:20: data source classes failed: Not permitted: list on snapshot.storage.k8s.io.v1.volumesnapshotclasses)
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
  callout: loading
  table: loading
  section: loading
  code: loading
  text: loading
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
    callout "The drain would stop before it evicts a pod": warn, Cannot delete Pods that declare no controller: shop/debug.
    text: Lets no new pods onto the node, and evicts 11 pods. Pods of DaemonSets stay, and disruption budgets are kept. It gives up after 5 minutes.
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
          row: FEATURE_* | every key | features
          row: * | every key | keys
          row: MODE | production | —
          row: DB_PASSWORD | key password | db
          row: REGION | key region | site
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
          row: /var/lib/web | — | read and write | web-data | data (persistentVolumeClaim)
          row: /etc/web/site.yaml | site.yaml | read only | site | config (configMap)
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
    list: error: service.yaml:33:21: data source endpoints failed: Not permitted: get on core.v1.endpoints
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
  table: error: serviceaccount.yaml:46:13: data source clusterRoleBindings failed: Not permitted: list on rbac.authorization.k8s.io.v1.clusterrolebindings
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
    field "Bad link": click me <javascript:alert(1)>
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
