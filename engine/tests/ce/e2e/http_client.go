// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// apiClient drives the TiBridge Web API the way the browser does. It keeps the
// bearer token so a scenario reads like the user's clicks.
type apiClient struct {
	base     string
	password string
	token    string
	client   *http.Client
}

func newAPIClient(base, password string) *apiClient {
	return &apiClient{base: base, password: password, client: &http.Client{Timeout: 60 * time.Second}}
}

// Login authenticates as the built-in administrator and stores the token.
func (c *apiClient) Login(ctx context.Context) error {
	body, err := c.do(ctx, http.MethodPost, "/api/auth/login", map[string]string{
		"username": "admin", "password": c.password,
	})
	if err != nil {
		return err
	}
	var result struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("decode login: %w", err)
	}
	if result.Token == "" {
		return fmt.Errorf("login returned no token: %s", body)
	}
	c.token = result.Token
	return nil
}

// Post issues an authenticated POST. A nil payload sends no body, which is how
// the start/pause/resume/compare/repair actions are invoked.
func (c *apiClient) Post(ctx context.Context, path string, payload any) error {
	_, err := c.do(ctx, http.MethodPost, path, payload)
	return err
}

// Get issues an authenticated GET.
func (c *apiClient) Get(ctx context.Context, path string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, path, nil)
}

// CreateTask posts a task and returns its id.
func (c *apiClient) CreateTask(ctx context.Context, payload any) (string, error) {
	body, err := c.do(ctx, http.MethodPost, "/api/ticdc/tasks", payload)
	if err != nil {
		return "", err
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		return "", fmt.Errorf("decode task: %w", err)
	}
	if created.ID == "" {
		return "", fmt.Errorf("create returned no task id: %s", body)
	}
	return created.ID, nil
}

// WaitState polls a task until it reports the wanted lifecycle state.
func (c *apiClient) WaitState(ctx context.Context, task, want string, timeout time.Duration) error {
	return poll(ctx, timeout, func() (bool, error) {
		body, err := c.Get(ctx, "/api/ticdc/tasks/"+task)
		if err != nil {
			return false, err
		}
		var detail struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(body, &detail); err != nil {
			return false, fmt.Errorf("decode task detail: %w", err)
		}
		return detail.State == want, nil
	}, fmt.Sprintf("task %s state %q", task, want))
}

// WaitCompare polls a task until its compare field reports the wanted outcome.
func (c *apiClient) WaitCompare(ctx context.Context, task, want string, timeout time.Duration) error {
	return poll(ctx, timeout, func() (bool, error) {
		body, err := c.Get(ctx, "/api/ticdc/tasks/"+task)
		if err != nil {
			return false, err
		}
		var detail struct {
			Compare string `json:"compare"`
		}
		if err := json.Unmarshal(body, &detail); err != nil {
			return false, fmt.Errorf("decode task detail: %w", err)
		}
		return detail.Compare == want, nil
	}, fmt.Sprintf("task %s compare %q", task, want))
}

func (c *apiClient) do(ctx context.Context, method, path string, payload any) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	response, err := c.client.Do(request)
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

// poll retries condition until it holds, the context ends, or the timeout
// elapses. It replaces the Python scripts' `until(condition, name, seconds)`
// helper and never sleeps a fixed amount before the first attempt.
func poll(ctx context.Context, timeout time.Duration, condition func() (bool, error), description string) error {
	deadline := time.Now().Add(timeout)
	var last error
	for {
		ok, err := condition()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if time.Now().After(deadline) {
			if last != nil {
				return fmt.Errorf("timed out waiting for %s: %w", description, last)
			}
			return fmt.Errorf("timed out waiting for %s", description)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
