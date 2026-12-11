// Copyright 2018 PingCAP, Inc.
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

package filter

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestToEventType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input    string
		expected EventType
	}{
		{"all", AllEvent},
		{"ALL", AllEvent},
		{"all ddl", AllDDL},
		{"insert", InsertEvent},
		{"Update", UpdateEvent},
		{"create database", CreateDatabase},
		{"create schema", CreateDatabase},
		{"drop schema", DropDatabase},
		{"alter schema", AlterDatabase},
		{"multi schema change", MultiSchemaChange},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.input, func(t *testing.T) {
			t.Parallel()
			got, err := toEventType(tt.input)
			require.NoError(t, err)
			require.Equal(t, tt.expected, got)
		})
	}
}

func TestToEventTypeInvalid(t *testing.T) {
	t.Parallel()

	got, err := toEventType("not-an-event")
	require.Error(t, err)
	require.Equal(t, NullEvent, got)
}

func TestClassifyEvent(t *testing.T) {
	t.Parallel()

	require.Equal(t, dml, ClassifyEvent(InsertEvent))
	require.Equal(t, dml, ClassifyEvent(UpdateEvent))
	require.Equal(t, dml, ClassifyEvent(DeleteEvent))

	require.Equal(t, ddl, ClassifyEvent(CreateTable))
	require.Equal(t, ddl, ClassifyEvent(CreateDatabase))
	require.Equal(t, ddl, ClassifyEvent(AlterTable))

	require.Equal(t, incompatibleDDL, ClassifyEvent(DropColumn))
	require.Equal(t, incompatibleDDL, ClassifyEvent(DropTable))
	require.Equal(t, incompatibleDDL, ClassifyEvent(ModifyColumn))

	require.Equal(t, NullEvent, ClassifyEvent(NullEvent))
	require.Equal(t, NullEvent, ClassifyEvent(EventType("unknown-event")))
}

func TestBinlogEventRuleToLower(t *testing.T) {
	t.Parallel()

	rule := &BinlogEventRule{SchemaPattern: "MyDB", TablePattern: "MyTable"}
	rule.ToLower()
	require.Equal(t, "mydb", rule.SchemaPattern)
	require.Equal(t, "mytable", rule.TablePattern)
}

func TestBinlogEventRuleValid(t *testing.T) {
	t.Parallel()

	rule := &BinlogEventRule{
		Action:     Do,
		Events:     []EventType{"insert", "insert"},
		SQLPattern: []string{"^drop"},
	}
	require.NoError(t, rule.Valid())
	require.NotNil(t, rule.sqlRegularExp)

	// Invalid action.
	badAction := &BinlogEventRule{Action: "invalid", Events: []EventType{InsertEvent}}
	require.Error(t, badAction.Valid())

	// Invalid event type.
	badEvent := &BinlogEventRule{Action: Do, Events: []EventType{"nope"}}
	require.Error(t, badEvent.Valid())

	// Invalid regular expression.
	badRegex := &BinlogEventRule{Action: Do, Events: []EventType{InsertEvent}, SQLPattern: []string{"("}}
	require.Error(t, badRegex.Valid())
}

func TestNewBinlogEventNilRules(t *testing.T) {
	t.Parallel()

	b, err := NewBinlogEvent(false, nil)
	require.NoError(t, err)
	require.NotNil(t, b)
}

func TestBinlogEventFilterNil(t *testing.T) {
	t.Parallel()

	var b *BinlogEvent
	action, err := b.Filter("db", "tbl", InsertEvent, "")
	require.NoError(t, err)
	require.Equal(t, Do, action)
}

func TestBinlogEventFilterNoMatch(t *testing.T) {
	t.Parallel()

	b, err := NewBinlogEvent(false, []*BinlogEventRule{
		{SchemaPattern: "other_db", TablePattern: "*", Events: []EventType{AllEvent}, Action: Ignore},
	})
	require.NoError(t, err)

	action, err := b.Filter("db", "tbl", InsertEvent, "")
	require.NoError(t, err)
	require.Equal(t, Do, action)
}

func TestBinlogEventFilterIgnore(t *testing.T) {
	t.Parallel()

	b, err := NewBinlogEvent(false, []*BinlogEventRule{
		{SchemaPattern: "*", TablePattern: "*", Events: []EventType{InsertEvent}, Action: Ignore},
	})
	require.NoError(t, err)

	action, err := b.Filter("db", "tbl", InsertEvent, "")
	require.NoError(t, err)
	require.Equal(t, Ignore, action)
}

func TestBinlogEventFilterDoNonMatchIgnored(t *testing.T) {
	t.Parallel()

	b, err := NewBinlogEvent(false, []*BinlogEventRule{
		{SchemaPattern: "*", TablePattern: "*", Events: []EventType{InsertEvent}, Action: Do},
	})
	require.NoError(t, err)

	// Insert matches the Do rule.
	action, err := b.Filter("db", "tbl", InsertEvent, "")
	require.NoError(t, err)
	require.Equal(t, Do, action)

	// A delete event does not match the Do rule, so it is ignored.
	action, err = b.Filter("db", "tbl", DeleteEvent, "")
	require.NoError(t, err)
	require.Equal(t, Ignore, action)
}

func TestBinlogEventFilterErrorAction(t *testing.T) {
	t.Parallel()

	b, err := NewBinlogEvent(false, []*BinlogEventRule{
		{SchemaPattern: "*", TablePattern: "*", Events: []EventType{AllEvent}, Action: Error},
	})
	require.NoError(t, err)

	action, err := b.Filter("db", "tbl", InsertEvent, "")
	require.NoError(t, err)
	require.Equal(t, Error, action)
}

func TestBinlogEventFilterSQLPattern(t *testing.T) {
	t.Parallel()

	b, err := NewBinlogEvent(false, []*BinlogEventRule{
		{SchemaPattern: "*", TablePattern: "*", Events: []EventType{AllDDL}, Action: Ignore, SQLPattern: []string{"(?i)drop table"}},
	})
	require.NoError(t, err)

	// Matches SQL pattern.
	action, err := b.Filter("db", "tbl", DropTable, "DROP TABLE t")
	require.NoError(t, err)
	require.Equal(t, Ignore, action)

	// Event type does not match AllDDL? DropTable is ddl, and action is Ignore;
	// matchEvent returns true only for AllDDL, so it is ignored regardless.
	action, err = b.Filter("db", "tbl", CreateTable, "create table t (a int)")
	require.NoError(t, err)
	require.Equal(t, Ignore, action)
}

func TestBinlogEventFilterCaseInsensitive(t *testing.T) {
	t.Parallel()

	b, err := NewBinlogEvent(false, []*BinlogEventRule{
		{SchemaPattern: "MyDB", TablePattern: "MyTable", Events: []EventType{InsertEvent}, Action: Ignore},
	})
	require.NoError(t, err)

	// Matching is case insensitive and the rule patterns are lowered.
	action, err := b.Filter("mydb", "mytable", InsertEvent, "")
	require.NoError(t, err)
	require.Equal(t, Ignore, action)
}

func TestBinlogEventAddRemoveRule(t *testing.T) {
	t.Parallel()

	b, err := NewBinlogEvent(false, nil)
	require.NoError(t, err)

	rule := &BinlogEventRule{SchemaPattern: "*", TablePattern: "*", Events: []EventType{InsertEvent}, Action: Ignore}
	require.NoError(t, b.AddRule(rule))

	action, err := b.Filter("db", "tbl", InsertEvent, "")
	require.NoError(t, err)
	require.Equal(t, Ignore, action)

	require.NoError(t, b.RemoveRule(rule))
	action, err = b.Filter("db", "tbl", InsertEvent, "")
	require.NoError(t, err)
	require.Equal(t, Do, action)
}

func TestBinlogEventAddRuleNil(t *testing.T) {
	t.Parallel()

	b, err := NewBinlogEvent(false, nil)
	require.NoError(t, err)
	require.NoError(t, b.AddRule(nil))

	var nilB *BinlogEvent
	require.NoError(t, nilB.AddRule(&BinlogEventRule{}))
}

func TestBinlogEventAddRuleInvalid(t *testing.T) {
	t.Parallel()

	b, err := NewBinlogEvent(false, nil)
	require.NoError(t, err)
	require.Error(t, b.AddRule(&BinlogEventRule{Action: "bad"}))
}
