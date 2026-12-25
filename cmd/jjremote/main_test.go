package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOwnerTokenLifecycle(t *testing.T) {
	p := filepath.Join(t.TempDir(), "owner-token")
	first, e := ownerToken(p)
	if e != nil || len(first) < 32 {
		t.Fatal("token creation failed")
	}
	second, e := ownerToken(p)
	if e != nil || first != second {
		t.Fatal("token identity not stable")
	}
	fi, e := os.Stat(p)
	if e != nil {
		t.Fatal(e)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0600 {
		t.Fatal("token not private")
	}
	if e = os.WriteFile(p, []byte("too-short"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = ownerToken(p); e == nil {
		t.Fatal("malformed token accepted")
	}
}
