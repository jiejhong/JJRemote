package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// This subprocess only exercises the JSONL permission bridge. It cannot
// execute a command. The real native process tests use a loopback model.
func TestRPCPermissionHelper(t *testing.T) {
	if os.Getenv("JJREMOTE_RPC_FIXTURE") != "1" {
		return
	}
	s := bufio.NewScanner(os.Stdin)
	dec := func() map[string]any {
		if !s.Scan() {
			os.Exit(7)
		}
		var v map[string]any
		if json.Unmarshal(s.Bytes(), &v) != nil {
			os.Exit(8)
		}
		return v
	}
	request := dec()
	fmt.Printf("{\"id\":%v,\"result\":{}}\n", request["id"])
	for i := 0; i < 2; i++ {
		fmt.Println(`{"id":"approval-1","method":"item/commandExecution/requestApproval","params":{"threadId":"test-thread","turnId":"t"}}`)
		reply := dec()
		result, _ := reply["result"].(map[string]any)
		if result["decision"] != "decline" {
			os.Exit(9)
		}
	}
	fmt.Println(`{"id":"unknown-2","method":"unknown/request","params":{"threadId":"test-thread","turnId":"t"}}`)
	reply := dec()
	if reply["error"] == nil {
		os.Exit(10)
	}
	fmt.Println(`{"method":"turn/completed","params":{"threadId":"test-thread","turn":{"id":"t","status":"completed"}}}`)
	// Keep the transport alive until the caller closes it.
	for s.Scan() {
	}
	os.Exit(0)
}
func TestRPCDeclinesRequestsAndDeduplicates(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestRPCPermissionHelper$")
	cmd.Env = []string{"JJREMOTE_RPC_FIXTURE=1"}
	if v, ok := os.LookupEnv("SystemRoot"); ok {
		cmd.Env = append(cmd.Env, "SystemRoot="+v)
	}
	r, e := startRPC(cmd)
	if e != nil {
		t.Fatal(e)
	}
	defer r.close()
	stream, remove, e := r.subscribe("test-thread")
	if e != nil {
		t.Fatal(e)
	}
	defer remove()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if e = r.call(ctx, "initialize", map[string]any{}, nil); e != nil {
		t.Fatal(e)
	}
	denied := 0
	for {
		select {
		case f := <-stream:
			if f.Method == "jjremote/approvalDenied" {
				denied++
			}
			if strings.HasPrefix(f.Method, "turn/completed") {
				if denied != 2 {
					t.Fatalf("want one denial per distinct request, got %d", denied)
				}
				return
			}
		case <-ctx.Done():
			t.Fatal("permission bridge stalled")
		case <-r.done:
			t.Fatal("permission helper exited early")
		}
	}
}
