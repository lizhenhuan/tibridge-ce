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

package oraclefingerprint

import (
	"testing"

	"github.com/pingcap/ticdc/pkg/externalsource"
)

func TestRecoverableSnapshotRejectsNonSnapshots(t *testing.T) {
	t.Parallel()

	// A zero checkpoint is not a snapshot.
	if RecoverableSnapshot(externalsource.Checkpoint{}) {
		t.Fatal("a zero checkpoint must not be recoverable")
	}
	// An arbitrary stream position is not a snapshot.
	if RecoverableSnapshot(externalsource.Checkpoint{
		CommitSeq: 1,
		Position:  externalsource.Position{File: "redo", Offset: 1},
	}) {
		t.Fatal("a stream position must not be recoverable")
	}
}
