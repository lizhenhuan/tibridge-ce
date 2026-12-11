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

package damengdsn

import "testing"

func TestFormat(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		address  string
		user     string
		password string
		want     string
	}{
		{
			name:     "plain credentials",
			address:  "127.0.0.1:5236",
			user:     "SYSDBA",
			password: "SYSDBA",
			want:     "dm://SYSDBA:SYSDBA@127.0.0.1:5236/SYSDBA?loginEncrypt=true",
		},
		{
			name:     "host name and database user",
			address:  "dm.internal:5237",
			user:     "tibridge",
			password: "s3cret",
			want:     "dm://tibridge:s3cret@dm.internal:5237/tibridge?loginEncrypt=true",
		},
		{
			// go-dm parses the user info itself, so reserved characters must
			// stay literal instead of being percent-encoded by net/url.
			name:     "reserved characters stay literal",
			address:  "127.0.0.1:5236",
			user:     "user@example",
			password: "p@ss:w/rd?#%",
			want:     "dm://user@example:p@ss:w/rd?#%@127.0.0.1:5236/user@example?loginEncrypt=true",
		},
		{
			name:     "empty password",
			address:  "127.0.0.1:5236",
			user:     "SYSDBA",
			password: "",
			want:     "dm://SYSDBA:@127.0.0.1:5236/SYSDBA?loginEncrypt=true",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Format(tt.address, tt.user, tt.password); got != tt.want {
				t.Fatalf("Format(%q, %q, %q) = %q, want %q",
					tt.address, tt.user, tt.password, got, tt.want)
			}
		})
	}
}
