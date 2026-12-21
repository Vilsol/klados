package cluster

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
)

// Review of the connection state change: reproductions with exec plugins.

// An exec-plugin cluster that is down when it is connected to passes from
// refusing to checking to ready: calls were refused and now pass, so
// OnRecovery is due (its doc: "runs whenever a connected cluster whose calls
// were refused takes calls again").
func TestReview_RecoveryHooksRunForAnExecPluginCluster(t *testing.T) {
	for name, user := range map[string]func(t *testing.T) string{
		"token": func(*testing.T) string { return "{token: t0ken}" },
		"exec":  func(t *testing.T) string { p := newPlugin(t); p.touch(t, "ok"); return p.user() },
	} {
		t.Run(name, func(t *testing.T) {
			f := connectThrough(t, syntheticAPI(), user(t), (*clustertest.Outage).Refuse)
			var recovered atomic.Int32
			f.m.OnRecovery(func(string) { recovered.Add(1) })
			f.await(t, StatusError)
			_, refused := Unavailable(f.listPods(context.Background()))
			testza.AssertTrue(t, refused)
			f.outage.Restore()
			f.await(t, StatusConnected)
			testza.AssertNoError(t, f.listPods(context.Background()))
			for i := 0; i < 200 && recovered.Load() == 0; i++ {
				time.Sleep(10 * time.Millisecond)
			}
			testza.AssertEqual(t, int32(1), recovered.Load(), "statuses %v", f.log.statuses(f.id))
		})
	}
}

func clientCert(t *testing.T) (certPEM, keyPEM string, pool *x509.CertPool) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	testza.AssertNoError(t, err)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "user"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	testza.AssertNoError(t, err)
	kb, _ := x509.MarshalECPrivateKey(key)
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}))
	pool = x509.NewCertPool()
	pool.AppendCertsFromPEM([]byte(certPEM))
	return
}

// A gateway that demands a client certificate, which the exec plugin
// delivers (Teleport-like). The cluster is healthy throughout.
func TestReview_ClientCertificateGateway(t *testing.T) {
	cert, key, pool := clientCert(t)
	dir := t.TempDir()
	cred, _ := json.Marshal(map[string]any{"apiVersion": "client.authentication.k8s.io/v1", "kind": "ExecCredential",
		"status": map[string]any{"clientCertificateData": cert, "clientKeyData": key}})
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "cred"), cred, 0o600))
	cmd := filepath.Join(dir, "login")
	testza.AssertNoError(t, os.WriteFile(cmd, []byte("#!/bin/sh\ncat \"$(dirname \"$0\")/cred\"\n"), 0o755))

	srv := httptest.NewUnstartedServer(syntheticAPI())
	srv.EnableHTTP2 = true
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	srv.StartTLS()
	defer srv.Close()

	lg := &eventLog{}
	m := NewManager(lg.emit, nil, noopLogger())
	m.QuickMonitorForTest()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{exec: {apiVersion: client.authentication.k8s.io/v1, command: "+cmd+", interactiveMode: Never}}", map[string]string{"prod": srv.URL}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	defer func() { _ = m.DisconnectAll() }()
	f := linkFixture{m: m, log: lg, id: id}

	conn, _ := m.GetConnection(id)
	causes := map[string]int{}
	for range 300 {
		a := conn.monitor.get(context.Background(), conn.monitor.anonymous)
		if refusedAnonymous(a.err) {
			causes["recognised"]++
		} else {
			causes["taken for an outage: "+conn.monitor.cause(a.err)]++
		}
	}
	t.Log("anonymous probes:", causes)
	time.Sleep(5 * time.Second)
	t.Log("statuses:", f.log.statuses(id))
	testza.AssertNoError(t, f.listPods(context.Background()))
	for _, d := range f.log.on("status:" + id + ":problem") {
		t.Log("problem event:", d)
	}
	testza.AssertEqual(t, []string{"connecting", "connected"}, f.log.statuses(id))
}

// Credentials expire while the cluster is in use, and the plugin cannot renew
// them (a login that the user closes): how often is it started?
func TestReview_ExpiredCredentialsStartThePluginOnce(t *testing.T) {
	dir := t.TempDir()
	cmd := filepath.Join(dir, "login")
	testza.AssertNoError(t, os.WriteFile(cmd, []byte(`#!/bin/sh
cd "$(dirname "$0")" || exit 1
echo start >> runs
[ -e fail ] && { sleep 0.1; exit 3; }
echo '{"apiVersion":"client.authentication.k8s.io/v1","kind":"ExecCredential","status":{"token":"t0ken","expirationTimestamp":"'$(date -u -d '+2 seconds' +%Y-%m-%dT%H:%M:%SZ)'"}}'
`), 0o755))
	p := plugin{dir: dir}
	f := connectThrough(t, syntheticAPI(), p.user(), nil)
	f.await(t, StatusConnected)
	p.touch(t, "fail")
	time.Sleep(2500 * time.Millisecond)
	before := p.runs("start")
	done := make(chan error, 20)
	for range 20 {
		go func() { done <- f.listPods(context.Background()) }()
	}
	for range 20 {
		<-done
	}
	time.Sleep(500 * time.Millisecond)
	t.Logf("%d starts for 20 concurrent calls with expired credentials", p.runs("start")-before)
	testza.AssertTrue(t, p.runs("start")-before <= 2)
}
