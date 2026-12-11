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

package tidbcdc

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestBinding(t *testing.T) {
	t.Parallel()

	// The binding is the lower-case hex SHA-256 of the value.
	in := []byte("change-log-identity")
	wantSum := sha256.Sum256(in)
	want := hex.EncodeToString(wantSum[:])
	if got := Binding(in); got != want {
		t.Fatalf("Binding = %q, want %q", got, want)
	}

	// The empty value has the well-known SHA-256 digest.
	if got := Binding(nil); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("Binding(nil) = %q", got)
	}

	if Binding([]byte("a")) == Binding([]byte("b")) {
		t.Fatal("different values must have different bindings")
	}
	if got := len(Binding(in)); got != 64 {
		t.Fatalf("binding length = %d, want 64", got)
	}
}
