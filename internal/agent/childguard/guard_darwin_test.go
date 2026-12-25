//go:build darwin

package childguard

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func waitGroupGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(7 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(-pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("private child group %d did not stop", pid)
}

// Only this isolated helper becomes a child group, never an existing process.
func TestDedicatedOwnerHelper(t *testing.T) {
	if os.Getenv("JJREMOTE_DARWIN_GUARD_HELPER") != "1" {
		return
	}
	cmd := exec.Command("/bin/sleep", "30")
	if e := Prepare(cmd); e != nil {
		t.Fatal(e)
	}
	defer Abort(cmd)
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	release, e := Own(cmd)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	fmt.Println(cmd.Process.Pid)
	// Parent acceptance test SIGKILLs this helper while its child is alive.
	_ = cmd.Wait()
	os.Exit(0)
}

func TestDarwinParentHardKillReapsNativeGroup(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestDedicatedOwnerHelper$")
	cmd.Env = append(os.Environ(), "JJREMOTE_DARWIN_GUARD_HELPER=1")
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	line := make(chan string, 1)
	go func() {
		s := bufio.NewScanner(out)
		if s.Scan() {
			line <- s.Text()
		} else {
			line <- ""
		}
	}()
	var pid int
	select {
	case s := <-line:
		pid, e = strconv.Atoi(strings.TrimSpace(s))
		if e != nil || pid <= 1 {
			t.Fatalf("invalid fixture PID: %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("fixture startup timeout")
	}
	if syscall.Kill(-pid, 0) != nil {
		t.Fatal("fixture not alive before kill")
	}
	if e = cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	_ = cmd.Wait()
	waitGroupGone(t, pid)
}
func TestDarwinExplicitRelease(t *testing.T) {
	cmd := exec.Command("/bin/sleep", "30")
	if e := Prepare(cmd); e != nil {
		t.Fatal(e)
	}
	defer Abort(cmd)
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	release, e := Own(cmd)
	if e != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(e)
	}
	defer release()
	pid := cmd.Process.Pid
	release()
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(7 * time.Second):
		t.Fatal("explicit release timed out")
	}
	waitGroupGone(t, pid)
}
