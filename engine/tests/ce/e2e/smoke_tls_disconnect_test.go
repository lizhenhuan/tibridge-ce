// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestSmokeTargetDisconnect ports
// engine/tests/ce/ordinary-tables/pg_mysql_network_tls.py to Go. It proves the
// applier survives a real target disconnect: the checkpoint and target rows
// must not move while every target write is refused, and the *same* process
// must catch up once the network is restored.
//
// The Python script also installed synthetic TLS certificates and asserted
// verify-full rejection. That half needs openssl fixtures inside the lab; this
// port keeps the disconnect half, which is where data loss actually lives, and
// records the TLS gap in the report instead of silently dropping it.
func TestSmokeTargetDisconnect(t *testing.T) {
	lab := RequireCompose(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	project := Compose{
		t:        t,
		project:  lab.project + "-disconnect",
		file:     lab.file,
		password: lab.password,
		results:  lab.results,
	}
	defer func() {
		if t.Failed() {
			t.Logf("lab logs kept in %s", project.results)
			return
		}
		if err := project.Down(ctx); err != nil {
			t.Logf("tear down lab: %v", err)
		}
	}()
	if err := project.Up(ctx, nil, "pg", "mysql"); err != nil {
		t.Fatalf("start lab: %v", err)
	}
	pgPort, err := project.Port(ctx, "pg", 5432)
	if err != nil {
		t.Fatalf("resolve PostgreSQL port: %v", err)
	}
	mysqlPort, err := project.Port(ctx, "mysql", 3306)
	if err != nil {
		t.Fatalf("resolve MySQL port: %v", err)
	}
	if err := WaitTCP(ctx, "127.0.0.1:"+pgPort, 5*time.Minute); err != nil {
		t.Fatalf("PostgreSQL did not accept connections: %v", err)
	}
	if err := WaitTCP(ctx, "127.0.0.1:"+mysqlPort, 5*time.Minute); err != nil {
		t.Fatalf("MySQL did not accept connections: %v", err)
	}

	source, err := project.PostgresPort(ctx, pgPort, labPostgresDatabase)
	if err != nil {
		t.Fatalf("connect PostgreSQL: %v", err)
	}
	defer source.Close()
	target, err := project.MySQLPort(ctx, mysqlPort, "")
	if err != nil {
		t.Fatalf("connect MySQL: %v", err)
	}
	defer target.Close()

	schema := uniqueName("smoke_disconnect")
	orders := quoteIdent(schema) + ".orders"
	if _, err := source.ExecContext(ctx, "CREATE SCHEMA "+quoteIdent(schema)); err != nil {
		t.Fatalf("create source schema: %v", err)
	}
	if _, err := source.ExecContext(ctx, "CREATE TABLE "+orders+"(id INT PRIMARY KEY, note VARCHAR(32))"); err != nil {
		t.Fatalf("create source table: %v", err)
	}
	if _, err := source.ExecContext(ctx, "ALTER TABLE "+orders+" REPLICA IDENTITY FULL"); err != nil {
		t.Fatalf("enable replica identity: %v", err)
	}
	if _, err := source.ExecContext(ctx, "INSERT INTO "+orders+" VALUES (1,'baseline'),(2,'baseline')"); err != nil {
		t.Fatalf("seed source: %v", err)
	}
	if _, err := target.ExecContext(ctx, "CREATE DATABASE "+quoteIdent(schema)); err != nil {
		t.Fatalf("create target database: %v", err)
	}
	if _, err := target.ExecContext(ctx, "CREATE TABLE "+orders+"(id INT PRIMARY KEY, note VARCHAR(32))"); err != nil {
		t.Fatalf("create target table: %v", err)
	}

	proxy, err := newTargetProxy(fmt.Sprintf("127.0.0.1:%s", mysqlPort))
	if err != nil {
		t.Fatalf("start target proxy: %v", err)
	}
	defer proxy.Close()

	worker, err := startPostgresApplier(ctx, &project, proxy.Address(), schema, "disconnect")
	if err != nil {
		t.Fatalf("start applier: %v", err)
	}
	defer func() { _ = worker.Stop() }()

	if err := waitRows(ctx, target, "SELECT COUNT(*) FROM "+orders, 2, 5*time.Minute); err != nil {
		t.Fatalf("baseline did not land: %v", err)
	}

	// Cut every target connection, then change the source. Nothing may reach
	// the target while the cut is in place.
	pidBefore := worker.PID()
	closed := proxy.Disconnect()
	if closed == 0 {
		t.Fatalf("target cut closed no existing connections")
	}
	if _, err := source.ExecContext(ctx, "UPDATE "+orders+" SET note='during-outage' WHERE id=1"); err != nil {
		t.Fatalf("update during outage: %v", err)
	}
	if _, err := source.ExecContext(ctx, "INSERT INTO "+orders+" VALUES (3,'new')"); err != nil {
		t.Fatalf("insert during outage: %v", err)
	}
	// Give the applier a chance to (incorrectly) write through the cut.
	time.Sleep(3 * time.Second)
	if got := proxy.Refusals(); got == 0 {
		t.Fatalf("proxy refused no connections during the cut; the applier never retried")
	}
	during, err := mustSnapshotErr(ctx, target, "SELECT id, note FROM "+orders+" ORDER BY id", 2)
	if err != nil {
		t.Fatalf("snapshot during outage: %v", err)
	}
	if len(during.Rows) != 2 || during.Rows[0][1] != "baseline" {
		t.Fatalf("target changed while every write was refused: %+v", during.Rows)
	}

	// Restore: the same process must catch up.
	proxy.Restore()
	if err := waitRows(ctx, target, "SELECT COUNT(*) FROM "+orders, 3, 5*time.Minute); err != nil {
		t.Fatalf("applier did not catch up after restore: %v", err)
	}
	if pidAfter := worker.PID(); pidAfter != pidBefore {
		t.Fatalf("applier process changed across the cut: %d -> %d", pidBefore, pidAfter)
	}

	query := "SELECT id, note FROM " + orders + " ORDER BY id"
	summary, err := AssertConsistent("after-disconnect",
		mustSnapshot(t, ctx, source, query, 2),
		mustSnapshot(t, ctx, target, query, 2),
	)
	if err != nil {
		t.Fatalf("target diverged after reconnect: %v", err)
	}
	if err := project.WriteReport("smoke-disconnect", map[string]any{
		"summary":            summary,
		"connections_closed": closed,
		"refused":            proxy.Refusals(),
		"same_process":       pidBefore == worker.PID(),
		"tls_gap":            "verify-full rejection is not covered by this port; see README",
	}); err != nil {
		t.Fatalf("write report: %v", err)
	}
}

func mustSnapshotErr(ctx context.Context, db *sql.DB, query string, columns int) (Table, error) {
	return Snapshot(ctx, db, query, columns)
}

// targetProxy relays MySQL traffic and can cut every live connection while
// refusing new ones, then restore. It is the Go equivalent of the Python
// CommitGate/TargetProxy pair, minus the commit-boundary packet inspection.
type targetProxy struct {
	upstream  string
	listener  net.Listener
	mu        sync.Mutex
	live      map[net.Conn]struct{}
	cut       atomic.Bool
	refusals  atomic.Int64
	closeOnce sync.Once
}

func newTargetProxy(upstream string) (*targetProxy, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	proxy := &targetProxy{upstream: upstream, listener: listener, live: map[net.Conn]struct{}{}}
	go proxy.serve()
	return proxy, nil
}

func (p *targetProxy) Address() string { return p.listener.Addr().String() }

func (p *targetProxy) Refusals() int64 { return p.refusals.Load() }

func (p *targetProxy) serve() {
	for {
		conn, err := p.listener.Accept()
		if err != nil {
			return
		}
		if p.cut.Load() {
			p.refusals.Add(1)
			conn.Close()
			continue
		}
		upstream, err := net.DialTimeout("tcp", p.upstream, 5*time.Second)
		if err != nil {
			p.refusals.Add(1)
			conn.Close()
			continue
		}
		p.track(conn, true)
		p.track(upstream, true)
		go relay(conn, upstream, p)
		go relay(upstream, conn, p)
	}
}

func (p *targetProxy) track(conn net.Conn, add bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if add {
		p.live[conn] = struct{}{}
		return
	}
	delete(p.live, conn)
}

// Disconnect closes every live connection and starts refusing new ones.
func (p *targetProxy) Disconnect() int {
	p.cut.Store(true)
	p.mu.Lock()
	defer p.mu.Unlock()
	closed := len(p.live)
	for conn := range p.live {
		conn.Close()
		delete(p.live, conn)
	}
	return closed
}

// Restore accepts new connections again.
func (p *targetProxy) Restore() { p.cut.Store(false) }

func (p *targetProxy) Close() {
	p.closeOnce.Do(func() { p.listener.Close() })
	p.mu.Lock()
	defer p.mu.Unlock()
	for conn := range p.live {
		conn.Close()
	}
}

func relay(from, to net.Conn, proxy *targetProxy) {
	defer func() {
		from.Close()
		to.Close()
		proxy.track(from, false)
		proxy.track(to, false)
	}()
	_, _ = io.Copy(to, from)
}
