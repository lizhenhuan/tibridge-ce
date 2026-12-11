// Copyright 2026 TenSafe, Inc.

// Package e2e drives TiBridge CE end-to-end failure scenarios against a real
// lab. It is the Go replacement for the ad-hoc Python smoke scripts under
// engine/tests/ce; those remain only as scenario references.
//
// Every test in this package is gated on TIBRIDGE_E2E_LAB. Without it the
// package runs its pure-Go unit tests (consistency assertions, lab helpers)
// and skips the scenarios, so `go test ./...` stays hermetic.
//
// Run a scenario against the compose lab:
//
//	export TIBRIDGE_E2E_LAB=1
//	export TIBRIDGE_E2E_BINARY=$PWD/bin/ce/cdc-source
//	export TIBRIDGE_E2E_WEB=$PWD/web/dist/tibridge-web
//	export TIBRIDGE_E2E_ENGINE_DIR=$PWD/bin/ce
//	export TIBRIDGE_E2E_PROJECT=tibridge-ce-e2e
//	export CE_LAB_PASSWORD=...
//	go test -tags tibridge_ce -timeout 120m ./tests/ce/e2e -v
//
// The lab is the compose file in tests/ce/ordinary-tables/compose.yaml. Each
// scenario starts and tears down its own compose project through Compose, so a
// failed run never leaks a container into the next one.
package e2e
