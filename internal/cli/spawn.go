package cli

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// daemonReachable reports whether a daemon answers /healthz at addr.
func daemonReachable(addr string) bool {
	c := &http.Client{Timeout: 600 * time.Millisecond}
	resp, err := c.Get("http://" + addr + "/healthz")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// ensureDaemon makes sure a daemon is listening at addr. If none is and spawn is
// true, it launches a DETACHED `datagen daemon` (new session, so it outlives
// this client) and waits for it to become healthy. The child inherits this
// process's environment (so a key loaded from .env is passed through) and cwd.
func ensureDaemon(addr string, spawn bool) error {
	if daemonReachable(addr) {
		return nil
	}
	if !spawn {
		return fmt.Errorf("no daemon reachable at %s (run `datagen daemon`, or drop --no-spawn)", addr)
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable: %w", err)
	}
	logPath := filepath.Join(os.TempDir(), "datagen-daemon.log")
	logf, _ := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)

	cmd := exec.Command(exe, "daemon", "--listen", addr)
	if logf != nil {
		cmd.Stdout = logf
		cmd.Stderr = logf
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // detach into its own session
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("spawn daemon: %w", err)
	}
	_ = cmd.Process.Release()

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if daemonReachable(addr) {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("auto-started daemon did not become healthy at %s (see %s)", addr, logPath)
}
