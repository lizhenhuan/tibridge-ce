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
	"database/sql"
	"fmt"
	"time"

	"github.com/microsoft/go-mssqldb"
	"github.com/pingcap/log"
	"github.com/pingcap/ticdc/pkg/errors"
	"go.uber.org/zap"
)

// cdcEnableRetryDelays is the backoff used while SQL Server Agent finishes
// starting. sp_cdc_enable_table returns 14258 (sometimes 22832/22836) during
// that window even though the Agent service already reports Running; retrying
// for about a minute rides out a cold start instead of failing the task.
var cdcEnableRetryDelays = []time.Duration{
	2 * time.Second,
	4 * time.Second,
	8 * time.Second,
	16 * time.Second,
	30 * time.Second,
}

// IsCDCEnableTransient reports whether a SQL Server error is the Agent startup
// window rather than a real configuration or permission problem.
//
// 14258 is the dedicated "Cannot perform this operation while SQLServerAgent is
// starting" code. 22832/22836 are the generic CDC procedure codes that wrap it;
// they are treated as transient by number alone so a localized or reworded
// server message cannot silently disable the retry. The message is logged on
// every attempt so a non-Agent 22832/22836 is still diagnosable.
func IsCDCEnableTransient(err error) bool {
	if err == nil {
		return false
	}
	var serverErr mssql.Error
	if !errors.As(err, &serverErr) {
		return false
	}
	switch serverErr.Number {
	case 14258, 22832, 22836:
		return true
	}
	return false
}

// execCDCEnable runs a CDC enabling statement, retrying while SQL Server Agent
// is still starting. It stops immediately on any other error so permission
// problems keep their actionable message and original error number.
func execCDCEnable(ctx context.Context, db *sql.DB, stmt string, args ...any) error {
	for attempt := 0; ; attempt++ {
		if _, err := db.ExecContext(ctx, stmt, args...); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !IsCDCEnableTransient(err) {
				return err
			}
			if attempt >= len(cdcEnableRetryDelays) {
				return fmt.Errorf(
					"SQL Server Agent did not accept the CDC enable within %s; check that the SQL Server Agent service is running (sys.dm_server_services) and retry: %w",
					cdcEnableTotalDelay(), err)
			}
			delay := cdcEnableRetryDelays[attempt]
			log.Warn("mssql cdc enable hit the SQL Server Agent startup window; retrying",
				zap.Int("attempt", attempt+1), zap.Duration("delay", delay), zap.Error(err))
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
			continue
		}
		return nil
	}
}

func cdcEnableTotalDelay() time.Duration {
	var total time.Duration
	for _, delay := range cdcEnableRetryDelays {
		total += delay
	}
	return total
}
