// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// OrdinaryTableSpec describes one MySQL -> MySQL ordinary-table sync. The
// target is the lab MySQL service, which stands in for TiDB when TiDB is not
// started; the engine treats both as a MySQL-compatible sink.
type OrdinaryTableSpec struct {
	SourceTable string
	TargetTable string
	Applier     string
}

// RunReport is what a scenario records next to its logs.
type RunReport struct {
	ExitCode int      `json:"exit_code"`
	Log      string   `json:"log"`
	Checks   []string `json:"checks"`
}

// SyncOrdinaryTable runs `cdc-source mysql sync` to completion and returns the
// report. It is the Go equivalent of the Python smoke script's start/stop
// pair, minus the manual polling: the engine exits when the snapshot is done.
func (l *Lab) SyncOrdinaryTable(ctx context.Context, spec OrdinaryTableSpec) (RunReport, error) {
	l.t.Helper()
	sourcePort, err := l.Port(ctx, "mysql", 3306)
	if err != nil {
		return RunReport{}, err
	}
	passwordFile := filepath.Join(l.results, "password")
	if err := os.WriteFile(passwordFile, []byte(l.password), 0o600); err != nil {
		return RunReport{}, err
	}
	mapping := filepath.Join(l.results, "mapping-"+spec.Applier+".json")
	body, err := json.Marshal(map[string]any{
		"tables": []map[string]string{{
			"source":        spec.SourceTable,
			"target_schema": trimSchema(spec.TargetTable),
			"target_table":  trimTable(spec.TargetTable),
		}},
	})
	if err != nil {
		return RunReport{}, err
	}
	if err := os.WriteFile(mapping, body, 0o600); err != nil {
		return RunReport{}, err
	}
	logPath := filepath.Join(l.results, "sync-"+spec.Applier+".log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return RunReport{}, err
	}
	defer logFile.Close()

	command := exec.CommandContext(ctx, l.binary, "mysql", "sync",
		"--mysql-address", "127.0.0.1:"+sourcePort,
		"--mysql-user", "root",
		"--mysql-password-file", passwordFile,
		"--mysql-consistent-snapshot",
		"--mapping", mapping,
		"--applier-name", spec.Applier,
		"--source-id", "mysql:"+spec.Applier,
		"--checkpoint-schema", trimSchema(spec.TargetTable),
		"--checkpoint-interval", "500ms",
	)
	command.Env = append(os.Environ(), "MYSQL_APPLIER_SINK_URI="+
		fmt.Sprintf("mysql://root:%s@127.0.0.1:%s/?time-zone=UTC", l.password, sourcePort))
	command.Stdout = logFile
	command.Stderr = logFile
	runErr := command.Run()
	report := RunReport{Log: logPath, Checks: []string{"ordinary-table snapshot"}}
	if runErr != nil {
		var exit *exec.ExitError
		if ok := asExitError(runErr, &exit); ok {
			report.ExitCode = exit.ExitCode()
		}
		return report, fmt.Errorf("cdc-source mysql sync exited: %w (log %s)", runErr, logPath)
	}
	return report, nil
}

func asExitError(err error, target **exec.ExitError) bool {
	exit, ok := err.(*exec.ExitError)
	if ok {
		*target = exit
	}
	return ok
}

func trimSchema(qualified string) string {
	for index := 0; index < len(qualified); index++ {
		if qualified[index] == '.' {
			return qualified[:index]
		}
	}
	return qualified
}

func trimTable(qualified string) string {
	for index := len(qualified) - 1; index >= 0; index-- {
		if qualified[index] == '.' {
			return qualified[index+1:]
		}
	}
	return qualified
}

