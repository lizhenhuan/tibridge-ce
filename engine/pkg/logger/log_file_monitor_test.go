// Copyright 2025 PingCAP, Inc.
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

package logger

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsLumberjackBackupLog(t *testing.T) {
	t.Parallel()

	const (
		prefix = "cdc-"
		suffix = ".log"
	)

	require.True(t, isLumberjackBackupLog("cdc-2024-01-02T03-04-05.000.log", prefix, suffix))
	require.True(t, isLumberjackBackupLog("cdc-2024-01-02T03-04-05.000.log.gz", prefix, suffix+".gz"))

	// Wrong prefix.
	require.False(t, isLumberjackBackupLog("other-2024-01-02T03-04-05.000.log", prefix, suffix))
	// Wrong suffix.
	require.False(t, isLumberjackBackupLog("cdc-2024-01-02T03-04-05.000.txt", prefix, suffix))
	// Invalid timestamp.
	require.False(t, isLumberjackBackupLog("cdc-not-a-timestamp.log", prefix, suffix))
}

func TestCollectLogFileSizes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	logFile := filepath.Join(dir, "cdc.log")

	require.NoError(t, os.WriteFile(logFile, []byte("hello"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cdc-2024-01-02T03-04-05.000.log"), []byte("1234567"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cdc-2024-01-02T03-04-05.000.log.gz"), []byte("123"), 0o644))
	// Unrelated file must be ignored.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "unrelated.txt"), []byte("ignored"), 0o644))

	fileSize, totalSize := collectLogFileSizes(logFile)
	require.Equal(t, uint64(5), fileSize)
	require.Equal(t, uint64(5+7+3), totalSize)
}

func TestCollectLogFileSizesMissingFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, totalSize := collectLogFileSizes(filepath.Join(dir, "missing.log"))
	require.Zero(t, totalSize)
}

func TestStartLogFileMonitorEmptyLogFile(t *testing.T) {
	t.Parallel()

	// An empty log file path is a no-op and must not panic.
	require.NotPanics(t, func() {
		StartLogFileMonitor(t.Context(), "", 0)
	})
}
