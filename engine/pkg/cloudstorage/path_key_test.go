// Copyright 2024 PingCAP, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// See the License for the specific language governing permissions and
// limitations under the License.

package cloudstorage

import (
	"testing"

	"github.com/pingcap/ticdc/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestSchemaPathKeyParseDatabaseLevel(t *testing.T) {
	t.Parallel()

	var key SchemaPathKey
	key.Parse("db/meta/schema_100_0123456789.json")
	require.Equal(t, "db", key.Schema)
	require.Empty(t, key.Table)
	require.Equal(t, uint64(100), key.TableVersion)
}

func TestSchemaPathKeyParseTableLevel(t *testing.T) {
	t.Parallel()

	var key SchemaPathKey
	key.Parse("db/tbl/meta/schema_200_0987654321.json")
	require.Equal(t, "db", key.Schema)
	require.Equal(t, "tbl", key.Table)
	require.Equal(t, uint64(200), key.TableVersion)
}

func TestSchemaPathKeyGetKey(t *testing.T) {
	t.Parallel()

	require.Equal(t, "`db`.`tbl`", (&SchemaPathKey{Schema: "db", Table: "tbl"}).GetKey())
	require.Equal(t, "`db`.``", (&SchemaPathKey{Schema: "db"}).GetKey())
}

func TestSchemaPathKeyParseInvalidPanics(t *testing.T) {
	t.Parallel()

	// Wrong number of path segments.
	require.Panics(t, func() {
		var key SchemaPathKey
		key.Parse("db/tbl/file.json")
	})
	// Missing meta directory.
	require.Panics(t, func() {
		var key SchemaPathKey
		key.Parse("db/notmeta/schema_1_0123456789.json")
	})
}

func TestDMLPathKeyGenerateAndParseRoundTrip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		key           DMLPathKey
		dateSeparator config.DateSeparator
	}{
		{
			name: "schema table",
			key: DMLPathKey{
				SchemaPathKey: SchemaPathKey{Schema: "db", Table: "tbl", TableVersion: 100},
			},
			dateSeparator: config.DateSeparatorNone,
		},
		{
			name: "table id",
			key: DMLPathKey{
				SchemaPathKey:    SchemaPathKey{TableVersion: 200},
				UseTableIDAsPath: true,
				TableID:          42,
			},
			dateSeparator: config.DateSeparatorNone,
		},
		{
			name: "partition",
			key: DMLPathKey{
				SchemaPathKey: SchemaPathKey{Schema: "db", Table: "tbl", TableVersion: 300},
				PartitionNum:  7,
			},
			dateSeparator: config.DateSeparatorNone,
		},
		{
			name: "date year",
			key: DMLPathKey{
				SchemaPathKey: SchemaPathKey{Schema: "db", Table: "tbl", TableVersion: 400},
				Date:          "2024",
			},
			dateSeparator: config.DateSeparatorYear,
		},
		{
			name: "date month",
			key: DMLPathKey{
				SchemaPathKey: SchemaPathKey{Schema: "db", Table: "tbl", TableVersion: 500},
				Date:          "2024-06",
			},
			dateSeparator: config.DateSeparatorMonth,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fileIndex := &FileIndex{FileIndexKey: FileIndexKey{DispatcherID: "dispatcher-1", EnableTableAcrossNodes: true}, Idx: 12}
			filePath := tt.key.GenerateDMLFilePath(fileIndex, ".json", 4)
			require.Contains(t, filePath, "CDC_dispatcher-1_0012.json")

			var parsed DMLPathKey
			parsedIdx := parsed.ParseDMLFilePath(tt.dateSeparator, filePath, ".json")
			require.Equal(t, uint64(12), parsedIdx.Idx)
			require.Equal(t, "dispatcher-1", parsedIdx.DispatcherID)
			require.Equal(t, tt.key.TableVersion, parsed.TableVersion)
			require.Equal(t, tt.key.UseTableIDAsPath, parsed.UseTableIDAsPath)
			require.Equal(t, tt.key.TableID, parsed.TableID)
			require.Equal(t, tt.key.PartitionNum, parsed.PartitionNum)
			require.Equal(t, tt.key.Date, parsed.Date)
		})
	}
}

func TestDMLPathKeyGenerateIndexFilePath(t *testing.T) {
	t.Parallel()

	key := &DMLPathKey{SchemaPathKey: SchemaPathKey{Schema: "db", Table: "tbl", TableVersion: 1}}
	require.Equal(t, "db/tbl/1/meta/CDC.index", key.GenerateIndexFilePath(FileIndexKey{}))

	keyWithDispatcher := &DMLPathKey{SchemaPathKey: SchemaPathKey{Schema: "db", Table: "tbl", TableVersion: 1}}
	require.Contains(t, keyWithDispatcher.GenerateIndexFilePath(FileIndexKey{DispatcherID: "d1", EnableTableAcrossNodes: true}), "CDC_d1.index")
}

func TestDMLPathKeyParseIndexFilePath(t *testing.T) {
	t.Parallel()

	var key DMLPathKey
	require.NoError(t, key.ParseIndexFilePath(config.DateSeparatorNone, "db/tbl/100/meta/CDC.index"))
	require.Equal(t, "db", key.Schema)
	require.Equal(t, "tbl", key.Table)
	require.Equal(t, uint64(100), key.TableVersion)

	var key2 DMLPathKey
	require.NoError(t, key2.ParseIndexFilePath(config.DateSeparatorNone, "db/tbl/100/meta/CDC_d1.index"))
	require.Equal(t, uint64(100), key2.TableVersion)

	// Invalid index file name.
	var key3 DMLPathKey
	require.Error(t, key3.ParseIndexFilePath(config.DateSeparatorNone, "db/tbl/100/meta/not-index.json"))
}

func TestCompareDMLPathKey(t *testing.T) {
	t.Parallel()

	base := DMLPathKey{SchemaPathKey: SchemaPathKey{Schema: "db", Table: "tbl", TableVersion: 100}}

	older := base
	older.TableVersion = 99
	require.Equal(t, -1, CompareDMLPathKey(older, base))
	require.Equal(t, 1, CompareDMLPathKey(base, older))
	require.Equal(t, 0, CompareDMLPathKey(base, base))

	// Schema file marker sorts before data files with the same version.
	schemaKey := NewSchemaFileDMLPathKey(base.SchemaPathKey)
	require.Equal(t, -1, CompareDMLPathKey(schemaKey, base))
	require.True(t, schemaKey.IsSchemaFileDMLPathKey())
	require.False(t, base.IsSchemaFileDMLPathKey())

	// Table ID path sorts after schema/table path.
	tableIDKey := base
	tableIDKey.UseTableIDAsPath = true
	require.Equal(t, 1, CompareDMLPathKey(tableIDKey, base))
	require.Equal(t, -1, CompareDMLPathKey(base, tableIDKey))
}

func TestParseFileIndexFromFileName(t *testing.T) {
	t.Parallel()

	idx, err := ParseFileIndexFromFileName("CDC0000000005.json", ".json")
	require.NoError(t, err)
	require.Equal(t, uint64(5), idx.Idx)
	require.False(t, idx.EnableTableAcrossNodes)

	idx, err = ParseFileIndexFromFileName("CDC_dispatcher-1_0012.json", ".json")
	require.NoError(t, err)
	require.Equal(t, uint64(12), idx.Idx)
	require.Equal(t, "dispatcher-1", idx.DispatcherID)
	require.True(t, idx.EnableTableAcrossNodes)

	_, err = ParseFileIndexFromFileName("not-cdc.json", ".json")
	require.Error(t, err)

	_, err = ParseFileIndexFromFileName("CDCabc.json", ".json")
	require.Error(t, err)
}
