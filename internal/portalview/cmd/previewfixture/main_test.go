package main

import (
	"bytes"
	"os"
	"testing"
)

func TestCheckedInFixture(t *testing.T) {
	generated, err := build()
	if err != nil {
		t.Fatal(err)
	}
	checked, err := os.ReadFile("../../../../web/portal-preview/fixture.js")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(generated, bytes.ReplaceAll(checked, []byte("\r\n"), []byte("\n"))) {
		t.Fatal("preview fixture is stale; regenerate using go run ./internal/portalview/cmd/previewfixture")
	}
}
