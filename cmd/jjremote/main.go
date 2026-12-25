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

	"github.com/jiejhong/JJRemote/internal/agent/codex"
	"github.com/jiejhong/JJRemote/internal/agenthub"
	"github.com/jiejhong/JJRemote/internal/gateway"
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
	var addr, data, web, codexBin string
	flag.StringVar(&addr, "addr", "127.0.0.1:8314", "literal loopback listen address")
	flag.StringVar(&data, "data", ".jjremote", "private data directory")
	flag.StringVar(&web, "web", "web/dist", "built web assets directory")
	flag.StringVar(&codexBin, "codex-bin", "", "absolute supported Codex CLI binary; optional dedicated native agent")
	flag.Parse()
	if err := gateway.ValidateAddr(addr); err != nil {
		return err
	}
	a, e := filepath.Abs(data)
	if e != nil {
		return e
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
	idx := filepath.Join(web, "index.html")
	fi, e := os.Stat(idx)
	if e != nil || !fi.Mode().IsRegular() {
		return errors.New("web build not found; run npm ci and npm run build in web, or pass -web")
	}
	tokenPath := filepath.Join(a, "owner-token")
	token, e := ownerToken(tokenPath)
	if e != nil {
		return e
	}
	reg, e := plugin.Builtins()
	if e != nil {
		return e
	}
	store, e := session.Open(filepath.Join(a, "workbench.db"), reg)
	if e != nil {
		return e
	}
	defer store.Close()
	if e = store.MarkInterruptedByRestart(context.Background()); e != nil {
		return e
	}
	var hub *agenthub.Hub
	if codexBin != "" {
		adapter, err := codex.New(codexBin, filepath.Join(a, "codex-profile"))
		if err != nil {
			return err
		}
		hub, err = agenthub.New(store, adapter, filepath.Join(a, "agent-workspaces"))
		if err != nil {
			adapter.Close()
			return err
		}
		defer hub.Close()
	}
	h, e := gateway.New(store, reg, token, web, hub)
	if e != nil {
		return e
	}
	ln, e := net.Listen("tcp", addr)
	if e != nil {
		return e
	}
	defer ln.Close()
	server := http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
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
	fmt.Printf("JJRemote PR2 模拟工作台 http://%s\nOwner token file: %s\n", ln.Addr(), tokenPath)
	e = server.Serve(ln)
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
