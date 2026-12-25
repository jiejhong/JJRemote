package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/agent/claude"
	"github.com/jiejhong/JJRemote/internal/agent/codex"
	"github.com/jiejhong/JJRemote/internal/agent/opencode"
	"github.com/jiejhong/JJRemote/internal/agenthub"
	"github.com/jiejhong/JJRemote/internal/artifact"
	"github.com/jiejhong/JJRemote/internal/device"
	"github.com/jiejhong/JJRemote/internal/discovery"
	"github.com/jiejhong/JJRemote/internal/gateway"
	"github.com/jiejhong/JJRemote/internal/host"
	"github.com/jiejhong/JJRemote/internal/plugin"
	"github.com/jiejhong/JJRemote/internal/session"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	var discoveryConfig string
	var source sourceOptions
	var artifactConfig string
	var addr, data, web, codexBin, ocBin, ocProvider, ocModel, claudeBin, claudeProvider, claudeModel, tlsCert, tlsKey, deviceConfig, hostUsers, hostName, tsHost, n2nHost, n2nInterface, n2nCIDR string
	flag.StringVar(&addr, "addr", "127.0.0.1:8314", "literal listener IP:port (loopback default; explicit overlay flags for remote)")
	flag.StringVar(&data, "data", ".jjremote", "private data directory")
	flag.StringVar(&web, "web", "web/dist", "built web assets directory")
	flag.StringVar(&codexBin, "codex-bin", "", "absolute supported Codex CLI binary; optional dedicated native agent")
	flag.StringVar(&claudeBin, "claude-bin", "", "absolute Claude Code 2.1.353 executable")
	flag.StringVar(&claudeProvider, "claude-provider", "", "explicit loopback Anthropic-compatible endpoint")
	flag.StringVar(&claudeModel, "claude-model", "", "explicit local model ID")
	flag.StringVar(&ocBin, "opencode-bin", "", "absolute OpenCode 2.0.29 native binary")
	flag.StringVar(&ocProvider, "opencode-provider", "", "explicit loopback OpenAI-compatible /v1 endpoint (no ambient credentials)")
	flag.StringVar(&ocModel, "opencode-model", "", "explicit local provider model ID")
	flag.StringVar(&tlsCert, "tls-cert", "", "optional local TLS certificate PEM")
	flag.StringVar(&tlsKey, "tls-key", "", "optional local TLS private key PEM")
	flag.StringVar(&deviceConfig, "device-config", "", "absolute local private device allowlist JSON")
	flag.StringVar(&hostUsers, "host-users", "", "absolute private per-user native scope allowlist")
	flag.StringVar(&hostName, "host-name", "", "optional stable host display name")
	flag.StringVar(&tsHost, "ts-host", "", "explicit authorized Tailnet Host header (requires TLS and literal assigned TS IP)")
	flag.StringVar(&n2nHost, "n2n-host", "", "explicit N2N Host header (requires TLS and exact interface/CIDR)")
	flag.StringVar(&n2nInterface, "n2n-interface", "", "exact existing N2N overlay interface name")
	flag.StringVar(&n2nCIDR, "n2n-cidr", "", "explicit existing N2N IPv4 overlay network /24 to /30")
	devTSHTTP := flag.Bool("dev-ts-http", false, "development only: direct literal Tailscale IP HTTP, no TLS or proxy")
	flag.StringVar(&discoveryConfig, "existing-profile-config", "", "absolute private opt-in read-only native metadata profile configuration")
	flag.StringVar(&source.engine, "handoff-source-engine", "", "local controlled-source engine (codex/opencode/claude; no network listener)")
	flag.StringVar(&source.nativeID, "handoff-source-native-id", "", "exact pre-existing native session ID")
	flag.StringVar(&source.labID, "handoff-source-lab-session", "", "existing local LabSession for the controlled native workspace")
	flag.BoolVar(&source.confirm, "handoff-confirm-controlled-store", false, "confirm all writers of this dedicated native store use the same JJRemote data lock; previous local client has ended")
	flag.StringVar(&artifactConfig, "artifact-config", "", "absolute private read-only artifact root allowlist")
	flag.Parse()
	if source.enabled() && !source.valid() {
		return errors.New("complete handoff-source flags and explicit controlled-store confirmation required")
	}
	if source.enabled() && (tsHost != "" || n2nHost != "" || *devTSHTTP || tlsCert != "" || hostUsers != "" || discoveryConfig != "" || deviceConfig != "") {
		return errors.New("local handoff source must not expose a listener or use external profile discovery")
	}
	if source.enabled() {
		if (source.engine == "codex" && (codexBin == "" || ocBin != "" || claudeBin != "")) || (source.engine == "opencode" && (ocBin == "" || codexBin != "" || claudeBin != "")) || (source.engine == "claude" && (claudeBin == "" || codexBin != "" || ocBin != "")) {
			return errors.New("enable only selected native CLI for local handoff")
		}
	}

	if (tlsCert == "") != (tlsKey == "") {
		return errors.New("both TLS flags required")
	}
	remoteHost := tsHost
	var peerCIDR *net.IPNet
	var overlayCheck func() error
	if n2nHost != "" || n2nInterface != "" || n2nCIDR != "" {
		if *devTSHTTP || tsHost != "" || n2nHost == "" || n2nInterface == "" || n2nCIDR == "" {
			return errors.New("N2N requires all explicit flags and is mutually exclusive with Tailscale")
		}
		network, err := gateway.ValidateN2NAddr(addr, n2nHost, n2nInterface, n2nCIDR, tlsCert != "")
		if err != nil {
			return err
		}
		remoteHost = n2nHost
		peerCIDR = network
		overlayCheck = func() error {
			_, e := gateway.ValidateN2NAddr(addr, n2nHost, n2nInterface, n2nCIDR, tlsCert != "")
			return e
		}
	} else if *devTSHTTP {
		if tsHost == "" {
			return errors.New("dev-ts-http requires exact -ts-host")
		}
		check, err := gateway.ValidateDevTailnetAddr(addr, tsHost, tlsCert != "")
		if err != nil {
			return err
		}
		overlayCheck = check
	} else if tsHost != "" {
		if err := gateway.ValidateTailnetAddr(addr, tsHost, tlsCert != ""); err != nil {
			return err
		}
	} else if err := gateway.ValidateAddr(addr); err != nil {
		return err
	}
	a, e := filepath.Abs(data)
	if e != nil {
		return e
	}
	if source.enabled() {
		st, err := os.Lstat(filepath.Join(a, "workbench.db"))
		if err != nil || !st.Mode().IsRegular() {
			return errors.New("handoff requires the existing controlled store")
		}
	}
	if e = os.MkdirAll(a, 0700); e != nil {
		return e
	}
	dataInfo, e := os.Lstat(a)
	if e != nil || !dataInfo.IsDir() || (runtime.GOOS != "windows" && dataInfo.Mode().Perm()&0077 != 0) {
		return errors.New("data directory must be private (0700 on Unix), not a symbolic link")
	}
	if canonical, err := filepath.EvalSymlinks(a); err == nil {
		a = canonical
	} else {
		return err
	}
	unlock, e := lockData(a)
	if e != nil {
		return e
	}
	defer unlock()
	if !source.enabled() {
		idx := filepath.Join(web, "index.html")
		fi, e := os.Stat(idx)
		if e != nil || !fi.Mode().IsRegular() {
			return errors.New("web build not found; run npm ci and npm run build in web, or pass -web")
		}
	}
	tokenPath := filepath.Join(a, "owner-token")
	var token string
	if !source.enabled() {
		token, e = ownerToken(tokenPath)
		if e != nil {
			return e
		}
	}
	artifacts, e := artifact.Load(artifactConfig, a)
	if e != nil {
		return e
	}
	targets, e := device.Load(deviceConfig)
	if e != nil {
		return e
	}
	reg, e := plugin.BuiltinsDevices()
	if e != nil {
		return e
	}
	store, e := session.Open(filepath.Join(a, "workbench.db"), reg)
	if e != nil {
		return e
	}
	defer store.Close()
	if !source.enabled() {
		if e = store.ResetDevices(context.Background()); e != nil {
			return e
		}
	}
	var devices *device.Manager
	if !source.enabled() {
		devices, e = device.New(store, filepath.Join(a, "device-workspaces"), targets)
		if e != nil {
			return e
		}
		defer devices.Close()
		if e = store.MarkInterruptedByRestart(context.Background()); e != nil {
			return e
		}
	}
	var hub *agenthub.Hub
	var adapters []agent.Adapter
	if codexBin != "" {
		ca, err := codex.New(codexBin, filepath.Join(a, "codex-profile"))
		if err != nil {
			return err
		}
		adapters = append(adapters, ca)
	}
	if ocBin != "" {
		oc, err := opencode.New(ocBin, filepath.Join(a, "opencode-profile"), ocProvider, ocModel)
		if err != nil {
			for _, x := range adapters {
				x.Close()
			}
			return err
		}
		adapters = append(adapters, oc)
	}
	if claudeBin != "" {
		ca, err := claude.New(claudeBin, filepath.Join(a, "claude-profile"), claudeProvider, claudeModel)
		if err != nil {
			for _, x := range adapters {
				x.Close()
			}
			return err
		}
		adapters = append(adapters, ca)
	}
	if len(adapters) > 0 {
		hub, e = agenthub.New(store, adapters[0], filepath.Join(a, "agent-workspaces"), adapters[1:]...)
		if e != nil {
			for _, x := range adapters {
				x.Close()
			}
			return e
		}
		defer hub.Close()
	}
	if source.enabled() {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		bounded, stop := context.WithTimeout(ctx, 5*time.Minute)
		defer stop()
		return runHandoffSource(bounded, a, store, hub, source, os.Stdin)
	}
	hostID, e := host.HostID(a)
	if e != nil {
		return e
	}
	if hostName == "" {
		hostName, _ = os.Hostname()
	}
	existing, e := discovery.Load(discoveryConfig)
	if e != nil {
		return e
	}
	hostService, e := host.NewWithDiscovery(store, hub, hostID, hostName, token, hostUsers, existing)
	if e != nil {
		return e
	}
	hostService.SetHandoffRoot(a)
	h, e := gateway.NewWithArtifacts(store, reg, token, web, hub, devices, hostService, remoteHost, peerCIDR, overlayCheck, *devTSHTTP, artifacts)
	if e != nil {
		return e
	}
	if *devTSHTTP {
		fmt.Fprintln(os.Stderr, "WARNING: direct Tailnet development HTTP only; no browser TLS. Do not use for production.")
	}
	ln, e := net.Listen("tcp", addr)
	if e != nil {
		return e
	}
	defer ln.Close()
	server := http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	if closer, ok := h.(interface{ CloseStreams() }); ok {
		server.RegisterOnShutdown(closer.CloseStreams)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		sh, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = server.Shutdown(sh)
	}()
	scheme := "http"
	if tlsCert != "" {
		scheme = "https"
	}
	fmt.Printf("JJRemote PR5 工作台 %s://%s\nOwner token file: %s\n", scheme, ln.Addr(), tokenPath)
	if tlsCert != "" {
		e = server.ServeTLS(ln, tlsCert, tlsKey)
	} else {
		e = server.Serve(ln)
	}
	if errors.Is(e, http.ErrServerClosed) {
		<-shutdownDone
		return nil
	}
	return e
}
func ownerToken(path string) (string, error) {
	if fi, e := os.Lstat(path); e == nil {
		if !fi.Mode().IsRegular() || fi.Size() > 256 || (runtime.GOOS != "windows" && fi.Mode().Perm()&0077 != 0) {
			return "", errors.New("owner token must be a private regular file")
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return "", e
		}
		t := strings.TrimSpace(string(b))
		if len(t) < 32 || len(t) > 256 || strings.ContainsAny(t, "\r\n\t ") {
			return "", errors.New("invalid owner token file")
		}
		return t, nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return "", e
	}
	var raw [32]byte
	if _, e := rand.Read(raw[:]); e != nil {
		return "", e
	}
	t := base64.RawURLEncoding.EncodeToString(raw[:])
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", e
	}
	if _, e = f.WriteString(t + "\n"); e != nil {
		f.Close()
		return "", e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return "", e
	}
	return t, f.Close()
}
