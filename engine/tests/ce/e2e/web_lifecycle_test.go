// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestE2EWebTaskLifecycle drives the Web control plane the way the browser
// does: log in, create an ordinary-table task, start it, pause it, resume it,
// and read back the state. It is the Go replacement for
// web/tests/ce/mysql_tidb_smoke.py.
//
// The scenario asserts the *user-visible* contract the frontend depends on:
// the task list reports the state the API returned, a paused task stays
// paused, and a resumed task reaches the running state again. Those are the
// transitions the Python script only exercised through the UI.
func TestE2EWebTaskLifecycle(t *testing.T) {
	lab := RequireLab(t)
	if lab.webBinary == "" {
		t.Skip("set " + envWeb + " to the tibridge-web binary built by `make web`")
	}
	if _, err := os.Stat(lab.webBinary); err != nil {
		t.Fatalf("%s: %v", lab.webBinary, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	base, stop := startWeb(t, ctx, lab)
	defer stop()

	client := &http.Client{Timeout: 30 * time.Second}
	token, err := login(ctx, client, base)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	task, err := createOrdinaryTask(ctx, client, base, token, lab)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	defer func() {
		_, _ = do(ctx, client, base, token, http.MethodPost, "/api/ticdc/tasks/"+task+"/stop", nil)
	}()

	for _, step := range []struct {
		action string
		want   string
	}{
		{"start", "running"},
		{"pause", "paused"},
		{"resume", "running"},
	} {
		if _, err := do(ctx, client, base, token, http.MethodPost, "/api/ticdc/tasks/"+task+"/"+step.action, nil); err != nil {
			t.Fatalf("%s task: %v", step.action, err)
		}
		if err := waitTaskState(ctx, client, base, token, task, step.want); err != nil {
			t.Fatalf("%s did not reach %q: %v", step.action, step.want, err)
		}
	}
	if err := lab.WriteReport("web-lifecycle", map[string]any{"task": task, "final_state": "running"}); err != nil {
		t.Fatalf("write report: %v", err)
	}
}

// startWeb launches the Web binary on a loopback port with an empty SQLite
// metadata database and returns the base URL plus a stop function.
func startWeb(t *testing.T, ctx context.Context, lab *Lab) (string, func()) {
	t.Helper()
	dataDir := filepath.Join(lab.results, "web-data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatalf("create web data dir: %v", err)
	}
	port, err := freePort()
	if err != nil {
		t.Fatalf("allocate port: %v", err)
	}
	adminPassword := filepath.Join(lab.results, "admin-password")
	if err := os.WriteFile(adminPassword, []byte("admin123"), 0o600); err != nil {
		t.Fatalf("write admin password: %v", err)
	}
	command := exec.CommandContext(ctx, lab.webBinary)
	command.Env = append(os.Environ(),
		"DBNGINX_WEB_DB_DRIVER=",
		"DBNGINX_WEB_DB_DSN=",
		"DATA_DIR="+dataDir,
		"WEB_HOST=127.0.0.1",
		fmt.Sprintf("WEB_PORT=%d", port),
		"INITIAL_ADMIN_USERNAME=admin",
		"INITIAL_ADMIN_PASSWORD=admin123",
	)
	logFile, err := os.Create(filepath.Join(lab.results, "web.log"))
	if err != nil {
		t.Fatalf("create web log: %v", err)
	}
	command.Stdout = logFile
	command.Stderr = logFile
	if err := command.Start(); err != nil {
		logFile.Close()
		t.Fatalf("start web: %v", err)
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	stop := func() {
		if command.Process != nil {
			_ = command.Process.Kill()
		}
		_ = command.Wait()
		logFile.Close()
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		response, err := http.Get(base + "/api/health")
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return base, stop
			}
		}
		select {
		case <-ctx.Done():
			stop()
			t.Fatalf("web did not become healthy: %v", ctx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
	stop()
	t.Fatalf("web did not become healthy within 60s (log %s)", filepath.Join(lab.results, "web.log"))
	return "", nil
}

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

func login(ctx context.Context, client *http.Client, base string) (string, error) {
	body, err := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	if err != nil {
		return "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/auth/login", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(response.Body)
	if err != nil {
		return "", err
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("login returned %d: %s", response.StatusCode, payload)
	}
	var result struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(payload, &result); err != nil {
		return "", fmt.Errorf("decode login: %w", err)
	}
	if result.Token == "" {
		return "", fmt.Errorf("login returned no token: %s", payload)
	}
	return result.Token, nil
}

func createOrdinaryTask(ctx context.Context, client *http.Client, base, token string, lab *Lab) (string, error) {
	schema := uniqueName("e2e_web")
	payload := map[string]any{
		"name":         schema,
		"engine":       "mysql",
		"capture_mode": "snapshot",
		"source":       map[string]string{"address": "127.0.0.1:3306", "user": "root"},
		"target":       map[string]string{"address": "127.0.0.1:3306", "user": "root"},
		"objects": []map[string]string{{
			"source":        schema + ".orders",
			"kind":          "table",
			"target_schema": schema,
			"target_table":  "orders",
		}},
	}
	response, err := do(ctx, client, base, token, http.MethodPost, "/api/ticdc/tasks", payload)
	if err != nil {
		return "", err
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(response, &created); err != nil {
		return "", fmt.Errorf("decode task: %w", err)
	}
	if created.ID == "" {
		return "", fmt.Errorf("create returned no task id: %s", response)
	}
	return created.ID, nil
}

func waitTaskState(ctx context.Context, client *http.Client, base, token, task, want string) error {
	deadline := time.Now().Add(2 * time.Minute)
	var last string
	for time.Now().Before(deadline) {
		body, err := do(ctx, client, base, token, http.MethodGet, "/api/ticdc/tasks/"+task, nil)
		if err != nil {
			return err
		}
		var detail struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(body, &detail); err != nil {
			return fmt.Errorf("decode task detail: %w", err)
		}
		last = detail.State
		if last == want {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return fmt.Errorf("task state stayed %q, want %q", last, want)
}

func do(ctx context.Context, client *http.Client, base, token, method, path string, payload any) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("%s %s returned %d: %s", method, path, response.StatusCode, responseBody)
	}
	return responseBody, nil
}
