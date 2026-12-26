//go:build linux

// Isolated acceptance fixture only. It cannot connect to an actual daemon,
// external control plane or network. No Gateway or runtime is imported.
package tsnetfixture

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"tailscale.com/ipn/store/mem"
	"tailscale.com/net/netns"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

func requireIsolation(t *testing.T) {
	t.Helper()
	if os.Getenv("JJREMOTE_ISOLATED_TSNET") != "1" {
		t.Skip("explicit loopback-only namespace fixture")
	}
	if !strings.HasPrefix(filepath.Base(os.Getenv("HOME")), "jjremote-tsnet-fixture-home.") || os.Getenv("XDG_CONFIG_HOME") != os.Getenv("HOME") {
		t.Fatal("fixture requires separate temporary HOME")
	}
	ifs, e := net.Interfaces()
	if e != nil || len(ifs) != 1 || ifs[0].Flags&net.FlagLoopback == 0 || ifs[0].Flags&net.FlagUp == 0 {
		t.Fatal("fixture requires only an up loopback interface")
	}
}
func cert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fixture.invalid"}, DNSNames: []string{"fixture.invalid"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	b, e := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if e != nil {
		t.Fatal(e)
	}
	kb, e := x509.MarshalPKCS8PrivateKey(k)
	if e != nil {
		t.Fatal(e)
	}
	tc, e := tls.X509KeyPair(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: b}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}))
	if e != nil {
		t.Fatal(e)
	}
	c, e := x509.ParseCertificate(b)
	if e != nil {
		t.Fatal(e)
	}
	pool := x509.NewCertPool()
	pool.AddCert(c)
	return tc, pool
}
func TestIsolatedOverlayObserver(t *testing.T) {
	t.Run("different_users", func(t *testing.T) { runOverlayObserver(t, false) })
	t.Run("same_user_different_node", func(t *testing.T) { runOverlayObserver(t, true) })
}
func runOverlayObserver(t *testing.T, sameUser bool) {
	requireIsolation(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	// Disable tsnet network-namespace selection within the outer isolated
	// namespace; real interfaces and real daemon are not available.
	netns.SetEnabled(false)
	defer netns.SetEnabled(true)
	derp := integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")
	emptyCaps := tailcfg.NodeCapMap{}
	control := &testcontrol.Server{DERPMap: derp, DNSConfig: &tailcfg.DNSConfig{Proxied: true}, MagicDNSDomain: "fixture.invalid", RequireAuthKey: "fixture-only-key", AllOnline: true, AllNodesSameUser: sameUser, DefaultNodeCapabilities: &emptyCaps, Logf: logger.Discard}
	httpControl := httptest.NewUnstartedServer(control)
	control.HTTPTestServer = httpControl
	httpControl.Start()
	t.Cleanup(httpControl.Close)
	start := func(name string) (*tsnet.Server, *tailcfg.Node, netip.Addr) {
		t.Helper()
		s := &tsnet.Server{Dir: t.TempDir(), Hostname: name, ControlURL: httpControl.URL, AuthKey: "fixture-only-key", Store: new(mem.Store), Ephemeral: true, Logf: logger.Discard, UserLogf: logger.Discard}
		t.Cleanup(func() { s.Close() })
		status, e := s.Up(ctx)
		if e != nil {
			t.Fatalf("synthetic node start: %v", e)
		}
		n := control.Node(status.Self.PublicKey)
		if n == nil {
			t.Fatal("missing fixture control identity")
		}
		// The official fake control server omits some fields required by the
		// strict PR18 policy. Populate explicitly only in this synthetic map.
		n.StableTailnetID = tailcfg.StableTailnetID("fixture-tailnet")
		n.KeyExpiry = time.Now().Add(time.Hour)
		if name == "fixture-tagged" {
			n.Tags = []string{"tag:fixture"}
		}
		control.UpdateNode(n)
		return s, n, status.TailscaleIPs[0]
	}
	server, _, serverIP := start("fixture-server")
	allowed, want, allowedIP := start("fixture-personal")
	other, otherNode, otherIP := start("fixture-other")
	tagged, taggedNode, taggedIP := start("fixture-tagged")
	lc, e := server.LocalClient()
	if e != nil {
		t.Fatal(e)
	}
	wait := func(ip netip.Addr, n *tailcfg.Node) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			who, e := lc.WhoIs(ctx, ip.String())
			if e == nil && who.Node != nil && who.UserProfile != nil && who.Node.StableID == n.StableID && who.Node.StableTailnetID == n.StableTailnetID && who.Node.Key == n.Key && len(who.Node.Tags) == len(n.Tags) && !who.Node.KeyExpiry.IsZero() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("required synthetic WhoIs fields unavailable")
	}
	if want.StableID == otherNode.StableID || (want.User == otherNode.User) != sameUser {
		t.Fatal("incorrect distinct-node/user fixture")
	}
	wait(allowedIP, want)
	wait(otherIP, otherNode)
	wait(taggedIP, taggedNode)
	if control.NumNodes() != 4 {
		t.Fatal("unexpected synthetic node count")
	}
	// TLS listener only uses the private userspace overlay. No ordinary TCP
	// server is bound and private TLS root is passed solely to fixture clients.
	ln, e := server.Listen("tcp", ":8443")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	tc, roots := cert(t)
	tlsLn := tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{tc}, MinVersion: tls.VersionTLS13})
	var grant atomic.Bool
	grant.Store(true)
	var successful atomic.Int32
	h := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		deny := func() { http.Error(w, "fixture observer denied", 403) }
		if r.TLS == nil || r.Method != "GET" || r.URL.Path != "/observer/fixture-thread" || len(r.Header.Values("Authorization")) != 0 || r.Header.Get("X-JJRemote-Tailnet-Observer") != "1" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Tailscale-User-Login") != "" || !grant.Load() {
			deny()
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "https://fixture.invalid:8443" {
			deny()
			return
		}
		peer, e := netip.ParseAddrPort(r.RemoteAddr)
		if e != nil {
			deny()
			return
		}
		// The official tsnet listener owns the accepted overlay connection;
		// compare WhoIs with the independently configured exact fixture grant.
		who, e := lc.WhoIs(r.Context(), r.RemoteAddr)
		if e != nil || who.Node == nil || who.UserProfile == nil {
			deny()
			return
		}
		n := who.Node
		if n.StableID != want.StableID || n.StableTailnetID != want.StableTailnetID || n.User != want.User || who.UserProfile.ID != want.User || n.Key != want.Key || len(n.Tags) != 0 || n.Sharer != 0 || !n.MachineAuthorized || n.Expired || n.KeyExpiry.IsZero() || !time.Now().Before(n.KeyExpiry) || n.Online == nil || !*n.Online || n.IsWireGuardOnly || n.IsJailed || n.UnsignedPeerAPIOnly {
			deny()
			return
		}
		owned := false
		for _, a := range n.Addresses {
			if a.Addr() == peer.Addr() && a.Bits() == a.Addr().BitLen() {
				owned = true
			}
		}
		if !owned {
			deny()
			return
		}
		successful.Add(1)
		io.WriteString(w, "fixture-read-only")
	})}
	defer h.Close()
	go h.Serve(tlsLn)
	call := func(s *tsnet.Server, path, method, forward, origin string, wantStatus int) {
		t.Helper()
		transport := &http.Transport{DialContext: func(c context.Context, network, addr string) (net.Conn, error) {
			return s.Dial(c, "tcp", netip.AddrPortFrom(serverIP, 8443).String())
		}, TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "fixture.invalid", MinVersion: tls.VersionTLS13}, DisableKeepAlives: true}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
		req, e := http.NewRequestWithContext(ctx, method, "https://fixture.invalid:8443"+path, nil)
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("X-JJRemote-Tailnet-Observer", "1")
		if forward != "" {
			req.Header.Set("X-Forwarded-For", forward)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		out, e := client.Do(req)
		if e != nil {
			t.Fatalf("synthetic overlay request: %v", e)
		}
		defer out.Body.Close()
		if out.StatusCode != wantStatus {
			t.Fatalf("status %d want %d", out.StatusCode, wantStatus)
		}
		b, _ := io.ReadAll(out.Body)
		if wantStatus == 200 && string(b) != "fixture-read-only" {
			t.Fatal("wrong scoped content")
		}
	}
	call(allowed, "/observer/fixture-thread", "GET", "", "", 200)
	call(other, "/observer/fixture-thread", "GET", "", "", 403)
	call(tagged, "/observer/fixture-thread", "GET", "", "", 403)
	call(allowed, "/observer/other-thread", "GET", "", "", 403)
	call(allowed, "/observer/fixture-thread", "POST", "", "", 403)
	call(allowed, "/observer/fixture-thread", "GET", "fixture-header", "", 403)
	call(allowed, "/observer/fixture-thread", "GET", "", "https://foreign.invalid", 403)
	grant.Store(false)
	call(allowed, "/observer/fixture-thread", "GET", "", "", 403)
	grant.Store(true)
	changed := control.Node(want.Key)
	changed.Tags = []string{"tag:fixture-revoked"}
	control.UpdateNode(changed)
	wait(allowedIP, changed)
	call(allowed, "/observer/fixture-thread", "GET", "", "", 403)
	if successful.Load() != 1 {
		t.Fatal("unexpected accepted fixture reads")
	}
	t.Log("four synthetic nodes, real overlay TLS/WhoIs, exact authorized identity/scope, tagged/other/scope/revoke/retag denied")
}
