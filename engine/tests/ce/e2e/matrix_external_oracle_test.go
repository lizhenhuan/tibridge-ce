// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// oracleLab is the per-run Oracle capture account. The corpus runner creates a
// fresh account per lab so a rerun never reuses a stale password; every case
// then gets its own PDB user that owns the case table.
type oracleLab struct {
	port         string
	captureUser  string
	passwordFile string
}

const (
	oraclePDB     = "FREEPDB1"
	oracleService = "FREE"
)

// prepareOracleLab makes the disposable instance able to capture: ARCHIVELOG,
// supplemental logging, and a common user with the LogMiner privileges. It
// returns the account the applier connects with.
func prepareOracleLab(ctx context.Context, lab *Compose, port, results string) (*oracleLab, error) {
	// The image ships with ARCHIVELOG enabled but no archive destination
	// directory, so redo archives are lost and an early case fails with
	// "the redo ... is no longer available". Create the directory and pin the
	// destination before any capture starts.
	if _, err := lab.Run(ctx, "exec", "-u", "root", "oracle", "sh", "-c",
		"mkdir -p /opt/oracle/oradata/arch && chown -R oracle:oinstall /opt/oracle/oradata/arch"); err != nil {
		return nil, fmt.Errorf("prepare oracle archive directory: %w", err)
	}
	if _, err := oracleRunSQL(ctx, lab, false,
		"alter system set log_archive_dest_1='LOCATION=/opt/oracle/oradata/arch' scope=both sid='*';\n"+
			"alter system set log_archive_dest_state_1=enable scope=both sid='*';"); err != nil {
		return nil, fmt.Errorf("configure oracle archive destination: %w", err)
	}
	mode, err := oracleRunSQL(ctx, lab, false, "select log_mode||'/'||supplemental_log_data_min||'/'||force_logging from v$database;")
	if err != nil {
		return nil, fmt.Errorf("read oracle log mode: %w", err)
	}
	if !strings.Contains(mode, "ARCHIVELOG/YES/YES") {
		if _, err := oracleRunSQL(ctx, lab, false, "shutdown immediate\nstartup mount\n"+
			"alter database archivelog;\nalter database open;\n"+
			"alter database add supplemental log data;\nalter database force logging;"); err != nil {
			return nil, fmt.Errorf("enable oracle ARCHIVELOG: %w", err)
		}
	}
	user := "C##MX" + randomHex(3)
	password := randomHex(12)
	if _, err := oracleRunSQL(ctx, lab, false, fmt.Sprintf(`create user %s identified by "%s" container=all;
grant create session, set container, logmining, select any transaction, flashback any table, select any table, select_catalog_role to %s container=all;
grant execute on sys.dbms_logmnr to %s container=all;
grant select on sys.v_$logmnr_contents to %s container=all;
grant select on sys.v_$logmnr_logs to %s container=all;`,
		user, password, user, user, user, user)); err != nil {
		return nil, fmt.Errorf("create oracle capture user: %w", err)
	}
	passwordFile := filepath.Join(results, "oracle-capture.pwd")
	if err := os.WriteFile(passwordFile, []byte(password), 0o600); err != nil {
		return nil, fmt.Errorf("write oracle capture password: %w", err)
	}
	return &oracleLab{port: port, captureUser: user, passwordFile: passwordFile}, nil
}

// oracleRunSQL runs statements as sysdba, in the PDB for table work or in the
// root CDB for instance and common-user work.
func oracleRunSQL(ctx context.Context, lab *Compose, pdb bool, stmt string) (string, error) {
	script := "whenever oserror exit failure\nwhenever sqlerror exit failure rollback\n" +
		"set echo off verify off pagesize 0 feedback off heading off define off\n"
	if pdb {
		script += "alter session set container=" + oraclePDB + ";\n"
	}
	// sqlplus silently does nothing for a statement without a terminator but
	// still exits 0, so the corpus DDL must be terminated here.
	script += terminateSQL(stmt) + "\nexit\n"
	return lab.RunStdin(ctx, 10*time.Minute, script, "exec", "-T", "oracle", "sqlplus", "-s", "/ as sysdba")
}

// terminateSQL makes a single SQL*Plus statement executable. A CREATE TABLE
// without ";" is accepted with exit 0 but never runs.
func terminateSQL(stmt string) string {
	stmt = strings.TrimSpace(stmt)
	if stmt != "" && !strings.HasSuffix(stmt, ";") {
		stmt += ";"
	}
	return stmt
}

// oracleCaseOwner is the PDB user that owns one case's table; Oracle caps
// identifiers at 30 bytes and the runner schema is short enough already.
func oracleCaseOwner(schema string) string { return strings.ToUpper(schema) }

// oracleCreateOwner creates the PDB user that owns the case table.
func oracleCreateOwner(ctx context.Context, lab *Compose, owner string) error {
	_, err := oracleRunSQL(ctx, lab, true, "create user "+owner+" no authentication quota unlimited on users;")
	return err
}

// oracleDropOwner drops the case owner and its table.
func oracleDropOwner(lab *Compose, owner string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, _ = oracleRunSQL(ctx, lab, true, "drop user "+owner+" cascade;")
}

// oracleTableRefs returns the table reference exactly as the DDL wrote it
// (owner."MixedCase" stays quoted) and the stored name for the mapping, which
// Oracle resolves to upper case unless it was created quoted.
func oracleTableRefs(ddl string) (ref, name string, err error) {
	upper := strings.ToUpper(ddl)
	i := strings.Index(upper, "CREATE TABLE")
	if i < 0 {
		return "", "", fmt.Errorf("oracle source ddl has no CREATE TABLE: %q", ddl)
	}
	rest := strings.TrimSpace(ddl[i+len("CREATE TABLE"):])
	if strings.HasPrefix(strings.ToUpper(rest), "IF NOT EXISTS") {
		rest = strings.TrimSpace(rest[len("IF NOT EXISTS"):])
	}
	if rest == "" {
		return "", "", fmt.Errorf("oracle source ddl ends after CREATE TABLE")
	}
	if rest[0] == '"' {
		j := strings.Index(rest[1:], `"`)
		if j < 0 {
			return "", "", fmt.Errorf("oracle source ddl has an unterminated quoted table name: %q", ddl)
		}
		ref = rest[:j+2]
	} else {
		j := strings.IndexAny(rest, " \t\r\n(")
		if j < 0 {
			j = len(rest)
		}
		ref = rest[:j]
	}
	name = ref
	if dot := strings.LastIndex(name, "."); dot >= 0 {
		name = name[dot+1:]
	}
	name = strings.Trim(name, `"`)
	return ref, name, nil
}

// oracleSupplemental enables full-column supplemental logging on the case
// table, which LogMiner needs to emit every column's value.
func oracleSupplemental(ctx context.Context, lab *Compose, ddl string) error {
	ref, _, err := oracleTableRefs(ddl)
	if err != nil {
		return err
	}
	_, err = oracleRunSQL(ctx, lab, true, "alter table "+ref+" add supplemental log data (all) columns;")
	return err
}

// oracleCompare runs the engine's own row-for-row comparison (exit 0 means
// equal); the repo has no Go Oracle client to snapshot the source directly.
func oracleCompare(ctx context.Context, lab *Compose, spec DialectSpec, tidbPort string) error {
	binary := os.Getenv(envBinary)
	if binary == "" {
		return fmt.Errorf("%s must point at the cdc-source binary", envBinary)
	}
	emptyPW := filepath.Join(lab.results, "tidb-"+spec.Applier+".pwd")
	if err := os.WriteFile(emptyPW, nil, 0o600); err != nil {
		return err
	}
	mappingFile := filepath.Join(lab.results, "mapping-"+spec.Applier+".json")
	outDir := filepath.Join(lab.results, "compare-"+spec.Applier)
	cmd := exec.CommandContext(ctx, binary,
		"oracle", "sync-cmp",
		"--tidb-address", "127.0.0.1:"+tidbPort,
		"--tidb-user", "root", "--tidb-password-file", emptyPW,
		"--output-dir", outDir, "--recheck", "0",
		"--oracle-address", "127.0.0.1:"+spec.SourcePort,
		"--oracle-service", oracleService, "--oracle-pdb", oraclePDB,
		"--oracle-user", spec.SourceUser, "--oracle-password-file", spec.SourcePasswordFile,
		"--mapping", mappingFile)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("oracle sync-cmp reported a difference: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
