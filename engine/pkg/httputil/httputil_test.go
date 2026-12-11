// Copyright 2020 PingCAP, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// See the License for the specific language governing permissions and
// limitations under the License.

package httputil

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNewClientNilCredential(t *testing.T) {
	t.Parallel()

	client, err := NewClient(nil)
	require.NoError(t, err)
	require.NotNil(t, client)
	require.Equal(t, time.Duration(0), client.Timeout())
}

func TestSetTimeout(t *testing.T) {
	t.Parallel()

	client, err := NewClient(nil)
	require.NoError(t, err)
	client.SetTimeout(3 * time.Second)
	require.Equal(t, 3*time.Second, client.Timeout())
}

func TestGet(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	client, err := NewClient(nil)
	require.NoError(t, err)

	resp, err := client.Get(context.Background(), server.URL)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "ok", string(body))
}

func TestPostForm(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "application/x-www-form-urlencoded", r.Header.Get("Content-Type"))
		require.NoError(t, r.ParseForm())
		require.Equal(t, "bar", r.FormValue("foo"))
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	client, err := NewClient(nil)
	require.NoError(t, err)

	resp, err := client.PostForm(context.Background(), server.URL, url.Values{"foo": {"bar"}})
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestDoRequestSuccess(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "value", r.Header.Get("X-Test"))
		body, _ := io.ReadAll(r.Body)
		require.Equal(t, "payload", string(body))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("done"))
	}))
	defer server.Close()

	client, err := NewClient(nil)
	require.NoError(t, err)

	headers := http.Header{"X-Test": {"value"}}
	content, err := client.DoRequest(context.Background(), server.URL, http.MethodPost, headers, strings.NewReader("payload"))
	require.NoError(t, err)
	require.Equal(t, "done", string(content))
}

func TestDoRequestNon2xx(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("server error"))
	}))
	defer server.Close()

	client, err := NewClient(nil)
	require.NoError(t, err)

	_, err = client.DoRequest(context.Background(), server.URL, http.MethodGet, nil, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "server error")
}

func TestDoRequestInvalidURL(t *testing.T) {
	t.Parallel()

	client, err := NewClient(nil)
	require.NoError(t, err)

	_, err = client.DoRequest(context.Background(), "://bad-url", http.MethodGet, nil, nil)
	require.Error(t, err)
}

func TestCloseIdleConnections(t *testing.T) {
	t.Parallel()

	client, err := NewClient(nil)
	require.NoError(t, err)
	// Must not panic.
	require.NotPanics(t, client.CloseIdleConnections)
}
