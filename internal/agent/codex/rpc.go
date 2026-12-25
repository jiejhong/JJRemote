package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
)

type frame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}
type rpc struct {
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	writeMu       sync.Mutex
	mu            sync.Mutex
	seq           atomic.Uint64
	pending       map[string]chan frame
	subscriptions map[string]chan frame
	done          chan struct{}
	exited        chan struct{}
	releaseChild  func()
	end           sync.Once
}

func startRPC(cmd *exec.Cmd) (*rpc, error) {
	in, e := cmd.StdinPipe()
	if e != nil {
		return nil, e
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		in.Close()
		return nil, e
	}
	cmd.Stderr = io.Discard // vendor logs may contain private config; never forward raw stderr.
	if e = prepareChild(cmd); e != nil {
		_ = in.Close()
		return nil, e
	}
	defer abortChild(cmd)
	if e = cmd.Start(); e != nil {
		in.Close()
		return nil, e
	}
	release, e := ownChild(cmd)
	if e != nil {
		_ = in.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, e
	}
	r := &rpc{cmd: cmd, stdin: in, pending: map[string]chan frame{}, subscriptions: map[string]chan frame{}, done: make(chan struct{}), exited: make(chan struct{}), releaseChild: release}
	go r.read(out)
	return r, nil
}
func (r *rpc) close() {
	r.end.Do(func() {
		close(r.done)
		_ = r.stdin.Close()
		if r.releaseChild != nil {
			r.releaseChild()
		}
		if r.cmd.Process != nil {
			_ = r.cmd.Process.Kill()
		}
	})
}
func (r *rpc) read(out io.Reader) {
	defer func() { r.close(); _ = r.cmd.Wait(); close(r.exited) }()
	s := bufio.NewScanner(out)
	s.Buffer(make([]byte, 64<<10), 16<<20)
	seenRequests := map[string]bool{}
	for s.Scan() {
		var f frame
		if json.Unmarshal(s.Bytes(), &f) != nil {
			continue
		}
		if f.Method != "" {
			if len(f.ID) > 0 && string(f.ID) != "null" {
				// PR2 policy never approves remote prompts. Reject recognized approval
				// requests explicitly; all other server requests fail closed.
				requestKey := string(f.ID)
				duplicate := seenRequests[requestKey]
				if !duplicate {
					if len(seenRequests) >= 1024 {
						r.close()
						return
					}
					seenRequests[requestKey] = true
				}
				switch f.Method {
				case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
					_ = r.write(map[string]any{"id": f.ID, "result": map[string]string{"decision": "decline"}})
				default:
					_ = r.write(map[string]any{"id": f.ID, "error": map[string]any{"code": -32601, "message": "JJRemote PR2 does not authorize this server request"}})
				}
				if duplicate {
					continue
				}
				f.Method = "jjremote/approvalDenied"
			}
			var p struct {
				ThreadID string `json:"threadId"`
			}
			if json.Unmarshal(f.Params, &p) != nil || p.ThreadID == "" {
				continue
			}
			r.mu.Lock()
			sub := r.subscriptions[p.ThreadID]
			r.mu.Unlock()
			if sub != nil {
				select {
				case sub <- f:
				case <-r.done:
					return
				default:
					r.close()
					return
				}
			} // fail closed on overflow, never silently lose a turn
			continue
		}
		if len(f.ID) > 0 {
			r.mu.Lock()
			ch := r.pending[string(f.ID)]
			r.mu.Unlock()
			if ch != nil {
				select {
				case ch <- f:
				default:
				}
			}
		}
	}
}
func (r *rpc) write(v any) error {
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	select {
	case <-r.done:
		return errors.New("native transport closed")
	default:
	}
	return json.NewEncoder(r.stdin).Encode(v)
}
func (r *rpc) call(ctx context.Context, method string, params any, result any) error {
	// All RPCs have a fixed deadline even if caller has none.
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	id := r.seq.Add(1)
	key := fmt.Sprint(id)
	ch := make(chan frame, 1)
	r.mu.Lock()
	r.pending[key] = ch
	r.mu.Unlock()
	defer func() { r.mu.Lock(); delete(r.pending, key); r.mu.Unlock() }()
	written := make(chan error, 1)
	go func() { written <- r.write(map[string]any{"id": id, "method": method, "params": params}) }()
	select {
	case e := <-written:
		if e != nil {
			return e
		}
	case <-ctx.Done():
		r.close()
		return ctx.Err()
	case <-r.done:
		return errors.New("native transport closed")
	}
	select {
	case f := <-ch:
		if len(f.Error) > 0 && string(f.Error) != "null" {
			return fmt.Errorf("native RPC %s rejected", method)
		}
		if result != nil && json.Unmarshal(f.Result, result) != nil {
			return fmt.Errorf("native RPC %s invalid response", method)
		}
		return nil
	case <-r.done:
		return errors.New("native transport closed")
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (r *rpc) subscribe(thread string) (<-chan frame, func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.subscriptions[thread] != nil {
		return nil, nil, errors.New("thread already subscribed")
	}
	ch := make(chan frame, 512)
	r.subscriptions[thread] = ch
	return ch, func() {
		r.mu.Lock()
		if r.subscriptions[thread] == ch {
			delete(r.subscriptions, thread)
		}
		r.mu.Unlock()
	}, nil
}
