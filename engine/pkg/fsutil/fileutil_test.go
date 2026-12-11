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

package fsutil

import (
	"os"
	"path/filepath"
	"testing"

	cerror "github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func mustRFCCode(t *testing.T, err error) interface{} {
	t.Helper()
	code, ok := cerror.RFCCode(err)
	require.True(t, ok)
	return code
}

func TestIsDirAndWritable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, IsDirAndWritable(dir))
	// The temporary probe file must be cleaned up.
	_, err := os.Stat(filepath.Join(dir, ".writable.test"))
	require.True(t, os.IsNotExist(err))
}

func TestIsDirAndWritableNotExist(t *testing.T) {
	t.Parallel()

	err := IsDirAndWritable(filepath.Join(t.TempDir(), "missing"))
	require.Error(t, err)
	require.Equal(t, cerror.ErrCheckDirWritable.RFCCode(), mustRFCCode(t, err))
}

func TestIsDirAndWritableNotDir(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := filepath.Join(dir, "regular-file")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o600))

	err := IsDirAndWritable(file)
	require.Error(t, err)
	require.Equal(t, cerror.ErrCheckDirWritable.RFCCode(), mustRFCCode(t, err))
}

func TestIsDirWritable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, IsDirWritable(dir))
}

func TestIsDirReadWritable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, IsDirReadWritable(dir))
	_, err := os.Stat(filepath.Join(dir, "file.test"))
	require.True(t, os.IsNotExist(err))
}

func TestIsDirReadWritableNotExist(t *testing.T) {
	t.Parallel()

	err := IsDirReadWritable(filepath.Join(t.TempDir(), "missing"))
	require.Error(t, err)
	require.Equal(t, cerror.ErrCheckDirValid.RFCCode(), mustRFCCode(t, err))
}

func TestDiskInfoString(t *testing.T) {
	t.Parallel()

	info := &DiskInfo{
		All:             100,
		Used:            40,
		Free:            60,
		Avail:           50,
		AvailPercentage: 50,
	}
	expected := "{All: 100GB; Used: 40GB; Free: 60GB; Available: 50GB; Available Percentage: 50%}"
	require.Equal(t, expected, info.String())
}
