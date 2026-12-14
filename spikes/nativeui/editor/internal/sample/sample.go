// Package sample makes large, realistic Kubernetes YAML for tests,
// benchmarks and the demo's large-file mode.
package sample

import (
	"fmt"
	"strings"
)

const podDoc = `apiVersion: v1
kind: Pod
metadata:
  name: web-%[1]d
  namespace: team-%[2]d
  uid: 7f9c%[1]08d-1b2c-4d5e-8f90-a1b2c3d4e5f6
  resourceVersion: "%[3]d"
  labels:
    app.kubernetes.io/name: web
    app.kubernetes.io/instance: web-%[1]d
    team: team-%[2]d
  annotations:
    kubectl.kubernetes.io/restartedAt: "2026-12-14T10:%02[4]d:00Z"
    description: 'A pod with "quotes", a # that is not a comment, and ünïcödé'
spec:
  nodeName: node-%[4]d
  restartPolicy: Always
  containers:
    - name: app
      image: registry.example.com/web:1.%[4]d.0
      args: ["--port=8080", "--verbose", '--name=web-%[1]d']
      ports:
        - containerPort: 8080
          protocol: TCP
      env:
        - name: GREETING
          value: "héllo wörld 👋"
        - name: CONFIG
          value: |
            server:
              port: 8080
              tls: true
      resources:
        requests: {cpu: 100m, memory: 128Mi}
        limits:
          cpu: "1"
          memory: 512Mi
      readinessProbe:
        httpGet:
          path: /healthz
          port: 8080
        periodSeconds: 10 # check often
status:
  phase: Running
  podIP: 10.%[2]d.%[4]d.%[5]d
  conditions:
    - type: Ready
      status: "True"
      lastTransitionTime: 2026-12-14T10:00:00Z
`

// Pods returns a multi-document YAML stream of about size bytes.
func Pods(size int) string {
	var b strings.Builder
	b.Grow(size + 4096)
	for i := 0; b.Len() < size; i++ {
		if i > 0 {
			b.WriteString("---\n")
		}
		fmt.Fprintf(&b, podDoc, i, i%40, 1000+i, i%60, i%250)
	}
	return b.String()
}
