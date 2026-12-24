//go:build realapi && linux

// Package realapi runs a genuine kube-apiserver and etcd on loopback, for the
// tests that hold klados, and the fake API server of the other tests, against
// what a real one does. Nothing else of Kubernetes runs: no controller, no
// kubelet. `mise run test:realapi` brings the binaries.
package realapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// The users there are, each with a context of its name in the kubeconfig. Nobody
// is not let in, Limited may do nothing until a test grants it something.
const (
	Admin   = "admin"
	Limited = "limited"
	Nobody  = "nobody"
)

const startTimeout = 2 * time.Minute

// Server is one API server with its etcd. Its files are in a folder of its own,
// and its processes die with the one that started them.
type Server struct {
	dir                         string
	apiPort, etcdPort, peerPort int
	ca                          *authority
	api, etcd                   *process
	// Args are given to kube-apiserver after the harness' own.
	Args []string
}

// New prepares a Server in dir, which must exist.
func New(dir string, args ...string) (*Server, error) {
	s := &Server{dir: dir, Args: args}
	ports := []*int{&s.apiPort, &s.etcdPort, &s.peerPort}
	for _, p := range ports {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		defer ln.Close() // all are held until each has its own
		*p = ln.Addr().(*net.TCPAddr).Port
	}
	var err error
	if s.ca, err = newAuthority(dir); err != nil {
		return nil, err
	}
	if err := errors.Join(s.ca.issue("server"), s.ca.issue("etcd"), s.ca.serviceAccountKey()); err != nil {
		return nil, err
	}
	tokens := fmt.Sprintf("%s-token,%s,1,system:masters\n%s-token,%s,2\n", Admin, Admin, Limited, Limited)
	return s, errors.Join(os.WriteFile(s.path("tokens.csv"), []byte(tokens), 0o600), s.writeKubeconfig())
}

func (s *Server) path(name string) string { return filepath.Join(s.dir, name) }

// Kubeconfig is the path of the kubeconfig.
func (s *Server) Kubeconfig() string { return s.path("kubeconfig") }

func (s *Server) URL() string { return fmt.Sprintf("https://127.0.0.1:%d", s.apiPort) }

// Config is that of a client for user.
func (s *Server) Config(user string) *rest.Config {
	return &rest.Config{Host: s.URL(), BearerToken: user + "-token", TLSClientConfig: rest.TLSClientConfig{CAFile: s.path("ca.crt")}, QPS: 1000, Burst: 1000}
}

func (s *Server) writeKubeconfig() error {
	cfg := clientcmdapi.NewConfig()
	cfg.Clusters["real"] = &clientcmdapi.Cluster{Server: s.URL(), CertificateAuthority: s.path("ca.crt")}
	for _, user := range []string{Admin, Limited, Nobody} {
		cfg.AuthInfos[user] = &clientcmdapi.AuthInfo{Token: user + "-token"}
		cfg.Contexts[user] = &clientcmdapi.Context{Cluster: "real", AuthInfo: user, Namespace: "default"}
	}
	cfg.CurrentContext = Admin
	return clientcmd.WriteToFile(*cfg, s.Kubeconfig())
}

// Start starts both and returns once the API server is ready.
func (s *Server) Start(ctx context.Context) error {
	if err := s.StartEtcd(); err != nil {
		return err
	}
	if err := s.StartAPI(ctx); err != nil {
		s.Stop()
		return err
	}
	return nil
}

// Stop ends both; their files stay.
func (s *Server) Stop() {
	s.StopAPI(syscall.SIGKILL)
	s.StopEtcd()
}

func (s *Server) StartEtcd() (err error) {
	client, peer := fmt.Sprintf("https://127.0.0.1:%d", s.etcdPort), fmt.Sprintf("http://127.0.0.1:%d", s.peerPort)
	s.etcd, err = start(s.path("etcd.log"), "etcd", "--data-dir="+s.path("etcd-data"), "--name=real", "--unsafe-no-fsync",
		"--listen-client-urls="+client, "--advertise-client-urls="+client,
		"--cert-file="+s.path("etcd.crt"), "--key-file="+s.path("etcd.key"), "--trusted-ca-file="+s.path("ca.crt"), "--client-cert-auth",
		"--listen-peer-urls="+peer, "--initial-advertise-peer-urls="+peer, "--initial-cluster=real="+peer)
	return err
}

func (s *Server) StopEtcd() { s.etcd.stop(syscall.SIGKILL) }

// StartAPI starts the API server over the etcd there is.
func (s *Server) StartAPI(ctx context.Context) (err error) {
	s.api, err = start(s.path("apiserver.log"), "kube-apiserver", append([]string{
		fmt.Sprintf("--etcd-servers=https://127.0.0.1:%d", s.etcdPort),
		"--etcd-cafile=" + s.path("ca.crt"), "--etcd-certfile=" + s.path("etcd.crt"), "--etcd-keyfile=" + s.path("etcd.key"),
		"--bind-address=127.0.0.1", "--advertise-address=127.0.0.1", "--endpoint-reconciler-type=none", fmt.Sprintf("--secure-port=%d", s.apiPort),
		"--cert-dir=" + s.path("certs"), "--tls-cert-file=" + s.path("server.crt"), "--tls-private-key-file=" + s.path("server.key"),
		"--client-ca-file=" + s.path("ca.crt"), "--token-auth-file=" + s.path("tokens.csv"), "--authorization-mode=RBAC", "--anonymous-auth=false",
		"--service-account-issuer=https://kubernetes.default.svc", "--service-account-key-file=" + s.path("sa.pub"), "--service-account-signing-key-file=" + s.path("sa.key"),
		"--service-cluster-ip-range=10.0.0.0/24", "--allow-privileged",
		// Nobody makes the default service accounts here.
		"--disable-admission-plugins=ServiceAccount",
		"--shutdown-delay-duration=0s",
	}, s.Args...)...)
	if err != nil {
		return err
	}
	return s.awaitReady(ctx)
}

// StopAPI ends the API server by sig: SIGTERM is its orderly shutdown.
func (s *Server) StopAPI(sig syscall.Signal) { s.api.stop(sig) }

func (s *Server) awaitReady(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	client, err := rest.HTTPClientFor(s.Config(Admin))
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL()+"/readyz", nil)
		if err != nil {
			return err
		}
		if res, err := client.Do(req); err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the API server is not ready: %w\n%s", ctx.Err(), s.api.tail())
		case <-s.api.done:
			return fmt.Errorf("the API server ended\n%s", s.api.tail())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// RotateCA replaces the authority in the kubeconfig's file and what it issued.
// Both servers have to be started again; a client set up before trusts neither.
func (s *Server) RotateCA() error {
	ca, err := newAuthority(s.dir)
	if err != nil {
		return err
	}
	s.ca = ca
	return errors.Join(ca.issue("server"), ca.issue("etcd"))
}

// ServingCertificate is that which the API server shows now.
func (s *Server) ServingCertificate() (*x509.Certificate, error) {
	conn, err := tls.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", s.apiPort), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates[0], nil
}

// RotateCertificate gives the API server a new certificate of the same
// authority, which it takes up by itself within a minute.
func (s *Server) RotateCertificate() error { return s.ca.issue("server") }

type process struct {
	cmd  *exec.Cmd
	log  string
	done chan struct{}
}

func start(log, name string, args ...string) (*process, error) {
	bin, err := exec.LookPath(name)
	if err != nil {
		return nil, fmt.Errorf("%w: run the tests with `mise run test:realapi`", err)
	}
	out, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer out.Close()
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{cmd: cmd, log: log, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

// stop sends sig and returns when the process is gone, which SIGKILL sees to
// after 20 seconds.
func (p *process) stop(sig syscall.Signal) {
	if p == nil {
		return
	}
	_ = p.cmd.Process.Signal(sig)
	select {
	case <-p.done:
	case <-time.After(20 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

func (p *process) tail() string {
	b, _ := os.ReadFile(p.log)
	if lines := bytes.Split(b, []byte("\n")); len(lines) > 20 {
		b = bytes.Join(lines[len(lines)-20:], []byte("\n"))
	}
	return string(b)
}
