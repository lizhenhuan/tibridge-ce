// Copyright 2023 PingCAP, Inc.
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

package redo

import (
	"net/url"
	"testing"

	"github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestIsValidConsistentLevel(t *testing.T) {
	t.Parallel()

	require.True(t, IsValidConsistentLevel("none"))
	require.True(t, IsValidConsistentLevel("eventual"))
	require.False(t, IsValidConsistentLevel("strong"))
	require.False(t, IsValidConsistentLevel(""))
}

func TestIsConsistentEnabled(t *testing.T) {
	t.Parallel()

	require.False(t, IsConsistentEnabled("none"))
	require.True(t, IsConsistentEnabled("eventual"))
	require.False(t, IsConsistentEnabled("invalid"))
}

func TestIsValidConsistentStorage(t *testing.T) {
	t.Parallel()

	for _, scheme := range []string{"blackhole", "local", "nfs", "s3", "gcs", "gs", "azblob", "azure", "file", "noop"} {
		require.True(t, IsValidConsistentStorage(scheme), scheme)
	}
	require.False(t, IsValidConsistentStorage("kafka"))
	require.False(t, IsValidConsistentStorage(""))
}

func TestIsExternalStorage(t *testing.T) {
	t.Parallel()

	for _, scheme := range []string{"s3", "gcs", "gs", "azblob", "azure", "file", "noop"} {
		require.True(t, IsExternalStorage(scheme), scheme)
	}
	require.False(t, IsExternalStorage("local"))
	require.False(t, IsExternalStorage("nfs"))
}

func TestIsLocalStorage(t *testing.T) {
	t.Parallel()

	require.True(t, IsLocalStorage("local"))
	require.True(t, IsLocalStorage("nfs"))
	require.False(t, IsLocalStorage("s3"))
	require.False(t, IsLocalStorage("blackhole"))
}

func TestIsBlackholeStorage(t *testing.T) {
	t.Parallel()

	require.True(t, IsBlackholeStorage("blackhole"))
	require.True(t, IsBlackholeStorage("blackhole-something"))
	require.False(t, IsBlackholeStorage("s3"))
}

func TestFixLocalScheme(t *testing.T) {
	t.Parallel()

	u, err := url.Parse("local:///tmp/redo")
	require.NoError(t, err)
	FixLocalScheme(u)
	require.Equal(t, "file", u.Scheme)

	u, err = url.Parse("nfs:///tmp/redo")
	require.NoError(t, err)
	FixLocalScheme(u)
	require.Equal(t, "file", u.Scheme)

	u, err = url.Parse("s3://bucket/prefix")
	require.NoError(t, err)
	FixLocalScheme(u)
	require.Equal(t, "s3", u.Scheme)
}

func TestValidateStorageWithOptions(t *testing.T) {
	t.Parallel()

	opts := StorageValidationOptions{EnableIOCheck: false}

	// Valid external storage scheme skips IO check.
	u, err := url.Parse("s3://bucket/prefix")
	require.NoError(t, err)
	require.NoError(t, ValidateStorageWithOptions(u, opts))

	// Blackhole is always valid.
	u, err = url.Parse("blackhole://")
	require.NoError(t, err)
	require.NoError(t, ValidateStorageWithOptions(u, opts))

	// Invalid scheme is rejected.
	u, err = url.Parse("mysql://host:3306/db")
	require.NoError(t, err)
	err = ValidateStorageWithOptions(u, opts)
	require.Error(t, err)
	require.True(t, errors.ErrConsistentStorage.Equal(err))
}

func TestParseLogFileNameMeta(t *testing.T) {
	t.Parallel()

	commitTs, fileType, err := ParseLogFileName("capture_ks_cf_meta_uuid.meta")
	require.NoError(t, err)
	require.Equal(t, uint64(0), commitTs)
	require.Equal(t, RedoMetaFileType, fileType)
}

func TestParseLogFileNameLog(t *testing.T) {
	t.Parallel()

	commitTs, fileType, err := ParseLogFileName("capture_ks_cf_row_123_uuid.log")
	require.NoError(t, err)
	require.Equal(t, uint64(123), commitTs)
	require.Equal(t, RedoRowLogFileType, fileType)
}

func TestParseLogFileNameSort(t *testing.T) {
	t.Parallel()

	commitTs, fileType, err := ParseLogFileName("capture_ks_cf_ddl_456_uuid.log.sort")
	require.NoError(t, err)
	require.Equal(t, uint64(456), commitTs)
	require.Equal(t, "ddl", fileType)
}

func TestParseLogFileNameTmp(t *testing.T) {
	t.Parallel()

	commitTs, fileType, err := ParseLogFileName("capture_ks_cf_row_789_uuid.tmp")
	require.NoError(t, err)
	require.Equal(t, uint64(789), commitTs)
	require.Equal(t, RedoRowLogFileType, fileType)
}

func TestParseLogFileNameUnknownExt(t *testing.T) {
	t.Parallel()

	commitTs, fileType, err := ParseLogFileName("something.txt")
	require.NoError(t, err)
	require.Equal(t, uint64(0), commitTs)
	require.Empty(t, fileType)
}

func TestParseLogFileNameBadName(t *testing.T) {
	t.Parallel()

	_, _, err := ParseLogFileName("bad.log")
	require.Error(t, err)

	_, _, err = ParseLogFileName("a_b_c_row_notanumber_uuid.log")
	require.Error(t, err)
}
