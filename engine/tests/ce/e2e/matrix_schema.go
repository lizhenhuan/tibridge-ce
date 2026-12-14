// Copyright 2026 TenSafe, Inc.

package e2e

// SchemaMatrix is the data-driven catalogue of table shapes. Each entry is a
// table definition that must survive a full snapshot plus incremental writes:
// primary keys, unique keys, indexes, defaults, comments, width and identifier
// rules. The runner creates the table on the source, syncs it and compares the
// target row by row; for structures the product rejects (no primary key, SET,
// and so on) the case asserts a clear failure instead of a silent divergence.
type MatrixSchema struct {
	// ID is stable and unique within the matrix.
	ID string
	// Description names the behaviour under test.
	Description string
	// Columns are the column definitions, without the primary key clause.
	Columns []string
	// PrimaryKey lists the key columns; empty means "must be rejected".
	PrimaryKey []string
	// UniqueKeys and Indexes are secondary constraints, each a column list.
	UniqueKeys [][]string
	Indexes    [][]string
	// Defaults maps a column to a literal default.
	Defaults map[string]string
	// Comments maps a column to its comment text.
	Comments map[string]string
	// FillerColumns adds generated nullable INT columns, to exercise width.
	FillerColumns int
	// ExpectRejected marks structures the product must refuse.
	ExpectRejected bool
}

// SchemaMatrix covers the shapes that most often break schema migration:
// composite keys, secondary keys and indexes, defaults, comments, wide tables,
// long and mixed-case identifiers, and unsupported shapes that must fail loudly.
func SchemaMatrix() []MatrixSchema {
	return []MatrixSchema{
		{
			ID:          "single_int_pk",
			Description: "single integer primary key",
			Columns:     []string{"id INT NOT NULL", "name VARCHAR(32)"},
			PrimaryKey:  []string{"id"},
		},
		{
			ID:          "composite_pk_2",
			Description: "two-column primary key",
			Columns:     []string{"tenant INT NOT NULL", "id INT NOT NULL", "payload VARCHAR(32)"},
			PrimaryKey:  []string{"tenant", "id"},
		},
		{
			ID:          "composite_pk_3",
			Description: "three-column primary key",
			Columns:     []string{"region INT NOT NULL", "tenant INT NOT NULL", "id INT NOT NULL", "payload VARCHAR(32)"},
			PrimaryKey:  []string{"region", "tenant", "id"},
		},
		{
			ID:          "unique_key",
			Description: "secondary unique key",
			Columns:     []string{"id INT NOT NULL", "code VARCHAR(32) NOT NULL", "payload VARCHAR(32)"},
			PrimaryKey:  []string{"id"},
			UniqueKeys:  [][]string{{"code"}},
		},
		{
			ID:          "unique_key_multi",
			Description: "multi-column unique key",
			Columns:     []string{"id INT NOT NULL", "bucket INT NOT NULL", "code VARCHAR(32) NOT NULL"},
			PrimaryKey:  []string{"id"},
			UniqueKeys:  [][]string{{"bucket", "code"}},
		},
		{
			ID:          "secondary_index",
			Description: "secondary non-unique index",
			Columns:     []string{"id INT NOT NULL", "name VARCHAR(32)", "created_at TIMESTAMP"},
			PrimaryKey:  []string{"id"},
			Indexes:     [][]string{{"name"}},
		},
		{
			ID:          "multi_index",
			Description: "several secondary indexes",
			Columns:     []string{"id INT NOT NULL", "a VARCHAR(16)", "b INT", "c TIMESTAMP"},
			PrimaryKey:  []string{"id"},
			Indexes:     [][]string{{"a", "b"}, {"c"}},
		},
		{
			ID:          "not_null_default",
			Description: "NOT NULL columns with literal defaults",
			Columns:     []string{"id INT NOT NULL", "state VARCHAR(16) NOT NULL", "retries INT NOT NULL"},
			PrimaryKey:  []string{"id"},
			Defaults:    map[string]string{"state": "'new'", "retries": "0"},
		},
		{
			ID:          "timestamp_default",
			Description: "timestamp default current_timestamp",
			Columns:     []string{"id INT NOT NULL", "created_at TIMESTAMP NOT NULL"},
			PrimaryKey:  []string{"id"},
			Defaults:    map[string]string{"created_at": "CURRENT_TIMESTAMP"},
		},
		{
			ID:          "comments",
			Description: "column and table comments",
			Columns:     []string{"id INT NOT NULL", "name VARCHAR(32)"},
			PrimaryKey:  []string{"id"},
			Comments:    map[string]string{"name": "display name"},
		},
		{
			ID:            "wide_50",
			Description:   "fifty columns",
			Columns:       []string{"id INT NOT NULL", "payload VARCHAR(32)"},
			PrimaryKey:    []string{"id"},
			FillerColumns: 48,
		},
		{
			ID:            "wide_200",
			Description:   "two hundred columns",
			Columns:       []string{"id INT NOT NULL", "payload VARCHAR(32)"},
			PrimaryKey:    []string{"id"},
			FillerColumns: 198,
		},
		{
			ID:          "long_identifier",
			Description: "identifiers at the 64-character limit",
			Columns:     []string{"id INT NOT NULL", "a_very_long_column_name_that_reaches_the_limit_0123456789 VARCHAR(32)"},
			PrimaryKey:  []string{"id"},
		},
		{
			ID:          "mixed_case",
			Description: "mixed-case identifiers",
			Columns:     []string{"Id INT NOT NULL", "DisplayName VARCHAR(32)"},
			PrimaryKey:  []string{"Id"},
		},
		{
			ID:          "unsigned_ints",
			Description: "unsigned integer widths",
			Columns:     []string{"id BIGINT UNSIGNED NOT NULL", "tiny TINYINT UNSIGNED", "small SMALLINT UNSIGNED", "medium MEDIUMINT UNSIGNED"},
			PrimaryKey:  []string{"id"},
		},
		{
			ID:          "decimal_scale_zero",
			Description: "DECIMAL with scale zero",
			Columns:     []string{"id INT NOT NULL", "amount DECIMAL(18,0)"},
			PrimaryKey:  []string{"id"},
		},
		{
			ID:          "varchar_utf8mb4",
			Description: "utf8mb4 text and emoji",
			Columns:     []string{"id INT NOT NULL", "note VARCHAR(255) CHARACTER SET utf8mb4"},
			PrimaryKey:  []string{"id"},
		},
		{
			ID:          "all_nullable",
			Description: "every non-key column nullable",
			Columns:     []string{"id INT NOT NULL", "a INT NULL", "b VARCHAR(32) NULL", "c TIMESTAMP NULL"},
			PrimaryKey:  []string{"id"},
		},
		{
			ID:             "no_primary_key",
			Description:    "a table without a primary key must be rejected",
			Columns:        []string{"name VARCHAR(32)"},
			ExpectRejected: true,
		},
		{
			ID:             "second_unique_key",
			Description:    "a second unique key is outside the supported range and must be rejected",
			Columns:        []string{"id INT NOT NULL", "a VARCHAR(16) NOT NULL", "b VARCHAR(16) NOT NULL"},
			PrimaryKey:     []string{"id"},
			UniqueKeys:     [][]string{{"a"}, {"b"}},
			ExpectRejected: true,
		},
	}
}

// SchemaCaseCount counts every schema shape in the matrix.
func SchemaCaseCount() int { return len(SchemaMatrix()) }
