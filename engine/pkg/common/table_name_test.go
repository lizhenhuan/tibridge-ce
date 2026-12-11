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

package common

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTableNameString(t *testing.T) {
	t.Parallel()

	name := TableName{Schema: "db", Table: "tbl"}
	require.Equal(t, "db.tbl", name.String())
	require.Equal(t, "db", name.GetSchema())
	require.Equal(t, "tbl", name.GetTable())
}

func TestTableNameRouting(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		tableName    TableName
		expectRouted bool
		expectSchema string
		expectTable  string
		expectQuoted string
	}{
		{
			name:         "no routing",
			tableName:    TableName{Schema: "db", Table: "tbl"},
			expectRouted: false,
			expectSchema: "db",
			expectTable:  "tbl",
			expectQuoted: "`db`.`tbl`",
		},
		{
			name:         "schema only",
			tableName:    TableName{Schema: "db", Table: "tbl", TargetSchema: "target_db"},
			expectRouted: true,
			expectSchema: "target_db",
			expectTable:  "tbl",
			expectQuoted: "`target_db`.`tbl`",
		},
		{
			name:         "table only",
			tableName:    TableName{Schema: "db", Table: "tbl", TargetTable: "target_tbl"},
			expectRouted: true,
			expectSchema: "db",
			expectTable:  "target_tbl",
			expectQuoted: "`db`.`target_tbl`",
		},
		{
			name:         "both",
			tableName:    TableName{Schema: "db", Table: "tbl", TargetSchema: "tdb", TargetTable: "ttbl"},
			expectRouted: true,
			expectSchema: "tdb",
			expectTable:  "ttbl",
			expectQuoted: "`tdb`.`ttbl`",
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.expectRouted, tt.tableName.IsRouted())
			require.Equal(t, tt.expectSchema, tt.tableName.GetTargetSchema())
			require.Equal(t, tt.expectTable, tt.tableName.GetTargetTable())
			require.Equal(t, tt.expectQuoted, tt.tableName.QuoteTargetString())
		})
	}
}

func TestQuoteSchemaEscapesBacktick(t *testing.T) {
	t.Parallel()

	require.Equal(t, "`a``b`.`c``d`", QuoteSchema("a`b", "c`d"))
	require.Equal(t, "`x``y`", QuoteName("x`y"))
}

func TestEscapeName(t *testing.T) {
	t.Parallel()

	require.Equal(t, "plain", EscapeName("plain"))
	require.Equal(t, "a``b", EscapeName("a`b"))
	require.Equal(t, "````", EscapeName("``"))
}
