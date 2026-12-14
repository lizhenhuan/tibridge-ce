// Copyright 2026 TenSafe, Inc.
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

package mssqlcdc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/microsoft/go-mssqldb"
)

func TestIsCDCEnableTransient(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"agent still starting", mssql.Error{Number: 14258, Message: "Cannot perform this operation while SQLServerAgent is starting"}, true},
		{"enable while starting", mssql.Error{Number: 22836, Message: "Cannot perform this operation while SQLServerAgent is starting"}, true},
		{"enable number only", mssql.Error{Number: 22832, Message: "An error occurred during the execution of sys.sp_cdc_enable_table"}, true},
		{"other cdc state", mssql.Error{Number: 22837, Message: "Change Data Capture is already enabled"}, false},
		{"permission", mssql.Error{Number: 229, Message: "The EXECUTE permission was denied"}, false},
		{"connection", mssql.Error{Number: 4060, Message: "Cannot open database"}, false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsCDCEnableTransient(tc.err); got != tc.want {
				t.Fatalf("IsCDCEnableTransient(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestExecCDCEnableRidesOutTheAgentStartupWindow(t *testing.T) {
	previous := cdcEnableRetryDelays
	cdcEnableRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { cdcEnableRetryDelays = previous }()

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	mock.ExpectExec("sp_cdc_enable_table").
		WillReturnError(mssql.Error{Number: 14258, Message: "Cannot perform this operation while SQLServerAgent is starting"})
	mock.ExpectExec("sp_cdc_enable_table").
		WillReturnResult(sqlmock.NewResult(0, 0))
	if err := execCDCEnable(ctx, db, "EXEC sys.sp_cdc_enable_table @source_schema = @p1", "dbo"); err != nil {
		t.Fatalf("execCDCEnable: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestExecCDCEnableReportsTheAgentAfterExhaustion(t *testing.T) {
	previous := cdcEnableRetryDelays
	cdcEnableRetryDelays = []time.Duration{time.Millisecond}
	defer func() { cdcEnableRetryDelays = previous }()

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent := mssql.Error{Number: 14258, Message: "Cannot perform this operation while SQLServerAgent is starting"}
	for attempt := 0; attempt <= len(cdcEnableRetryDelays); attempt++ {
		mock.ExpectExec("sp_cdc_enable_table").WillReturnError(agent)
	}
	err = execCDCEnable(context.Background(), db, "EXEC sys.sp_cdc_enable_table @source_schema = @p1", "dbo")
	if err == nil {
		t.Fatal("expected the exhausted retry to fail")
	}
	if !strings.Contains(err.Error(), "SQL Server Agent service is running") {
		t.Fatalf("error does not point at the Agent: %v", err)
	}
	if !IsCDCEnableTransient(err) {
		t.Fatalf("the wrapped error must stay transient: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestExecCDCEnableStopsOnPermissionErrors(t *testing.T) {
	previous := cdcEnableRetryDelays
	cdcEnableRetryDelays = []time.Duration{time.Millisecond}
	defer func() { cdcEnableRetryDelays = previous }()

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectExec("sp_cdc_enable_table").
		WillReturnError(mssql.Error{Number: 229, Message: "The EXECUTE permission was denied"})
	if err := execCDCEnable(context.Background(), db, "EXEC sys.sp_cdc_enable_table @source_schema = @p1", "dbo"); err == nil {
		t.Fatal("expected the permission error to be returned")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
