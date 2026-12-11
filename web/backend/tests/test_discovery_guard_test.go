// Copyright 2026 TenSafe, Inc.

package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// `make test-web` used to run the Web backend suite through an explicit `-run`
// allowlist. A test that was not listed there never executed, and nothing failed
// when it was added — 108 of 162 tests were silently unreachable before the
// target became `go test ./...`.
//
// The allowlist is gone, so this guard now protects the property that matters:
// every Go test under the Web backend is selected by the command the Makefile
// actually runs, and the frontend glob still discovers every test file. It lives
// in its own package so it never depends on the list it is checking.

const (
	makefilePath = "Makefile"
	webBackend   = "web/backend"
	webFrontend  = "web/frontend"
)

// goTestFlags captures the flags of the `go test` invocation that targets the
// Web backend, so a reintroduced -run/-skip filter cannot narrow it unnoticed.
var goTestFlags = regexp.MustCompile("(?m)^\\tcd web/backend && (.*test.*)$")

// runFilter matches the selection flags that would silently drop tests.
var runFilter = regexp.MustCompile(`(?:^|\s)(?:-run|-skip)\s*(\S*)`)

// repoRoot resolves the repository root from this file's location, so the guard
// works no matter which directory `go test` runs in.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve the location of this test file")
	}
	// .../web/backend/tests/<file> -> .../
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

// TestWebBackendRunsEveryGoTest fails when the Makefile narrows the Web backend
// test run, or when a Go test file sits outside the packages that run covers.
func TestWebBackendRunsEveryGoTest(t *testing.T) {
	root := repoRoot(t)
	body, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	match := goTestFlags.FindSubmatch(body)
	if match == nil {
		t.Fatalf("could not find the `cd web/backend && go test` line in %s", makefilePath)
	}
	command := string(match[1])
	if !strings.Contains(command, "go test") && !strings.Contains(command, "$(GO) test") {
		t.Fatalf("the web backend target no longer runs go test: %q", command)
	}
	if !strings.Contains(command, "./...") {
		t.Errorf("the web backend test target must run ./..., got %q", command)
	}
	if filter := runFilter.FindStringSubmatch(command); filter != nil {
		t.Errorf("the web backend test target filters tests with %q; every test must run: %s",
			strings.TrimSpace(filter[0]), command)
	}

	tests := readGoTests(t, filepath.Join(root, "web", "backend"))
	if len(tests) == 0 {
		t.Fatal("no Go tests found under the Web backend")
	}
	// A test file outside the module tree would not be part of ./... .
	backendRoot := filepath.Join(root, "web", "backend") + string(os.PathSeparator)
	for path := range tests {
		if !strings.HasPrefix(path, backendRoot) {
			t.Errorf("test file %s is outside the Web backend module and never runs", path)
		}
	}
}

// TestFrontendTestFilesAreDiscovered guards the other half of the same problem:
// `npm test` runs `node --test tests/*.test.mjs`, so a test file with a different
// suffix silently never runs.
func TestFrontendTestFilesAreDiscovered(t *testing.T) {
	root := repoRoot(t)
	entries, err := os.ReadDir(filepath.Join(root, "web", "frontend", "tests"))
	if err != nil {
		t.Fatalf("read frontend tests: %v", err)
	}
	discovered := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".mjs") {
			continue
		}
		if !strings.HasSuffix(name, ".test.mjs") {
			t.Errorf("frontend test file %q does not match the `node --test tests/*.test.mjs` glob and never runs", name)
			continue
		}
		body, err := os.ReadFile(filepath.Join(root, "web", "frontend", "tests", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if len(jsTestName.FindAll(body, -1)) == 0 {
			t.Errorf("frontend test file %q contains no test() case", name)
			continue
		}
		discovered++
	}
	if discovered == 0 {
		t.Fatal("no frontend test files were discovered")
	}
}

var (
	goTestFunc = regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]+)\(`)
	jsTestName = regexp.MustCompile("(?m)^\\s*(?:test|it)\\(\\s*['\"`]([^'\"`]+)['\"`]")
)

// readGoTests returns the set of test files under root that declare a test
// function, keyed by path.
func readGoTests(t *testing.T, root string) map[string]bool {
	t.Helper()
	files := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name := entry.Name(); name == "testdata" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if goTestFunc.Match(body) {
			files[path] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return files
}
