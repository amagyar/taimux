package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/tmux"
)

func TestControllerClientProcess(t *testing.T) {
	namespace := os.Getenv("TAIMUX_CONTROLLER_TEST_NAMESPACE")
	if namespace == "" {
		return
	}
	c, err := tmux.NewClient("", namespace)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	info, err := New(c).Controller(context.Background(), "dev")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = json.NewEncoder(os.Stdout).Encode(info)
	os.Exit(0)
}

func TestControllerSingleOwnerAndBoundedRPC(t *testing.T) {
	ctx := context.Background()
	namespace := fmt.Sprintf("taimux-controller-%d", time.Now().UnixNano())
	c, err := tmux.NewClient("", namespace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.KillAll(ctx) })
	started, err := c.Start(ctx, tmux.StartOptions{Name: "dev", WorkDir: t.TempDir(), Command: []string{"/bin/sh"}})
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan ControllerInfo, 2)
	for range 2 {
		wg.Go(func() {
			cmd := exec.Command(exe, "-test.run=^TestControllerClientProcess$")
			cmd.Env = append(os.Environ(), "TAIMUX_CONTROLLER_TEST_NAMESPACE="+namespace)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Errorf("client process: %v (%s)", err, out)
				return
			}
			var result ControllerInfo
			if err := json.Unmarshal(out, &result); err != nil {
				t.Errorf("client response: %v (%s)", err, out)
				return
			}
			results <- result
		})
	}
	wg.Wait()
	close(results)
	owner := 0
	count := 0
	for result := range results {
		count++
		if result.SessionID != started.ID || result.PID <= 0 {
			t.Fatalf("unexpected controller identity: %+v", result)
		}
		if owner != 0 && owner != result.PID {
			t.Fatalf("two controllers started: %d and %d", owner, result.PID)
		}
		owner = result.PID
	}
	if count != 2 {
		t.Fatal("independent clients did not both connect")
	}
	dir, err := runtimeDir(namespace, started.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rpc.sock")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatalf("controller endpoint is not owner-only: %v, %v", info, err)
	}
	for _, body := range []string{
		fmt.Sprintf(`{"method":"ping","session_id":%q,"endpoint":"/tmp/other.sock"}`, started.ID),
		fmt.Sprintf(`{"method":"ping","session_id":%q,"args":{"pid":1}}`, started.ID),
		fmt.Sprintf(`{"method":"host_exec","session_id":%q,"args":{"command":"echo never"}}`, started.ID),
		`{"method":"ping","session_id":"wrong","args":{}}`,
	} {
		conn, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		_, err = fmt.Fprintln(conn, body)
		if err != nil {
			t.Fatal(err)
		}
		var response rpcResponse
		err = json.NewDecoder(conn).Decode(&response)
		conn.Close()
		if err != nil {
			t.Fatal(err)
		}
		if response.Error == nil || response.Error.Code != "invalid_argument" {
			t.Fatalf("unsafe request accepted: %s => %+v", body, response)
		}
	}
}
