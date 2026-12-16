package daemon

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monobuild/monobuild/api"
)

// selfSigned writes a certificate for 127.0.0.1 and its key into dir and returns a pool that trusts it
func selfSigned(t *testing.T, dir string) (certFile, keyFile string, roots *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "monobuild test"},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	roots = x509.NewCertPool()
	roots.AppendCertsFromPEM(certPEM)
	return certFile, keyFile, roots
}

// startRemote starts a daemon with the remote listener and returns its URL, a trusting pool and a valid token
func startRemote(t *testing.T) (d *testDaemon, address string, roots *x509.CertPool, token string) {
	t.Helper()
	certFile, keyFile, roots := selfSigned(t, t.TempDir())
	token, hash := NewToken()
	d = startDaemon(t, func(cfg *Config) {
		cfg.Remote = RemoteConfig{Listen: "127.0.0.1:0", TLSCert: certFile, TLSKey: keyFile, Tokens: []TokenConfig{{Name: "laptop", SHA256: hash}}}
	})
	info, err := api.NewClient(d.socket).Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(info.RemoteURL, "https://127.0.0.1:") {
		t.Fatalf("remote URL %q", info.RemoteURL)
	}
	return d, info.RemoteURL, roots, token
}

func TestRemoteToken(t *testing.T) {
	_, address, roots, token := startRemote(t)
	client, err := api.NewRemoteClient(address, token, roots)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := client.Info(t.Context()); err != nil || info.Version != "test" {
		t.Fatalf("info %+v, %v", info, err)
	}

	wrong, _ := api.NewRemoteClient(address, token+"x", roots)
	var problem *Problem
	if _, err := wrong.Info(t.Context()); !errors.As(err, &problem) || problem.Code != "UNAUTHENTICATED" {
		t.Fatalf("wrong token: %v", err)
	}

	plain := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
	resp, err := plain.Get(address + "/v1/daemon") // no Authorization header
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("no token: %d %v", resp.StatusCode, resp.Header)
	}
}

func TestRemoteRefusesLocalPath(t *testing.T) {
	d, address, roots, token := startRemote(t)
	client, _ := api.NewRemoteClient(address, token, roots)
	dir := d.workspace(t, `{"label": "a"}`)
	var problem *Problem
	if _, err := client.Create(t.Context(), request(dir)); !errors.As(err, &problem) || problem.Code != "WORKSPACE_TYPE_NOT_ALLOWED" {
		t.Fatalf("got %v", err)
	}
	if _, err := api.NewClient(d.socket).Create(t.Context(), request(dir)); err != nil {
		t.Fatalf("socket must still allow localPath: %v", err)
	}
}

func TestRemoteUntrustedCertificate(t *testing.T) {
	_, address, _, token := startRemote(t)
	client, _ := api.NewRemoteClient(address, token, nil)
	var unknown x509.UnknownAuthorityError
	if _, err := client.Info(t.Context()); !errors.As(err, &unknown) {
		t.Fatalf("got %v, want an unknown authority error", err)
	}
}

func TestNewRemoteClientChecks(t *testing.T) {
	for _, c := range []struct{ address, token string }{{"http://host:1", "t"}, {"https://", "t"}, {"https://host:1", ""}} {
		if _, err := api.NewRemoteClient(c.address, c.token, nil); err == nil {
			t.Errorf("%+v: expected error", c)
		}
	}
}

func TestNewToken(t *testing.T) {
	a, hash := NewToken()
	b, _ := NewToken()
	if !strings.HasPrefix(a, tokenPrefix) || len(a) < len(tokenPrefix)+26 || a == b || HashToken(a) != hash || len(hash) != 64 {
		t.Fatalf("tokens %q %q, hash %q", a, b, hash)
	}
}

func TestRemoteConfigCheck(t *testing.T) {
	_, hash := NewToken()
	valid := RemoteConfig{Listen: ":7780", TLSCert: "c", TLSKey: "k", Tokens: []TokenConfig{{Name: "a", SHA256: hash}}}
	if err := valid.check(); err != nil {
		t.Fatal(err)
	}
	if err := (&RemoteConfig{}).check(); err != nil {
		t.Fatal("off must be valid")
	}
	for name, change := range map[string]func(*RemoteConfig){
		"no port":    func(r *RemoteConfig) { r.Listen = "host" },
		"no cert":    func(r *RemoteConfig) { r.TLSCert = "" },
		"no tokens":  func(r *RemoteConfig) { r.Tokens = nil },
		"no name":    func(r *RemoteConfig) { r.Tokens = []TokenConfig{{SHA256: hash}} },
		"same name":  func(r *RemoteConfig) { r.Tokens = append(r.Tokens, r.Tokens[0]) },
		"short hash": func(r *RemoteConfig) { r.Tokens = []TokenConfig{{Name: "a", SHA256: "abc"}} },
	} {
		r := valid
		r.Tokens = append([]TokenConfig(nil), valid.Tokens...)
		change(&r)
		if err := r.check(); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
