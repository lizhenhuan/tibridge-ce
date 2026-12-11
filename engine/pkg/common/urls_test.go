// Copyright 2020 PingCAP, Inc.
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

package common

import (
	"testing"

	cerror "github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestNewURLs(t *testing.T) {
	t.Parallel()

	urls, err := NewURLs([]string{"http://127.0.0.1:2379", " http://127.0.0.1:2380 "})
	require.NoError(t, err)
	require.Len(t, urls, 2)
	// URLs are sorted by their string representation.
	require.Equal(t, "http://127.0.0.1:2379", urls[0].String())
	require.Equal(t, "http://127.0.0.1:2380", urls[1].String())
}

func TestNewURLsSchemes(t *testing.T) {
	t.Parallel()

	for _, scheme := range []string{"http", "https", "unix", "unixs"} {
		_, err := NewURLs([]string{scheme + "://127.0.0.1:2379"})
		require.NoError(t, err, scheme)
	}
}

func TestNewURLsErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		strs []string
	}{
		{name: "empty", strs: nil},
		{name: "bad scheme", strs: []string{"ftp://127.0.0.1:2379"}},
		{name: "missing port", strs: []string{"http://example.com"}},
		{name: "with path", strs: []string{"http://127.0.0.1:2379/path"}},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := NewURLs(tt.strs)
			require.Error(t, err)
			code, ok := cerror.RFCCode(err)
			require.True(t, ok)
			require.Equal(t, cerror.ErrURLFormatInvalid.RFCCode(), code)
		})
	}
}

func TestURLsString(t *testing.T) {
	t.Parallel()

	urls, err := NewURLs([]string{"http://127.0.0.1:2379", "http://127.0.0.1:2380"})
	require.NoError(t, err)
	require.Equal(t, "http://127.0.0.1:2379,http://127.0.0.1:2380", urls.String())
	require.Equal(t, []string{"http://127.0.0.1:2379", "http://127.0.0.1:2380"}, urls.StringSlice())
}

func TestURLsValue(t *testing.T) {
	t.Parallel()

	v, err := NewURLsValue("http://127.0.0.1:2379,http://127.0.0.1:2380")
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1:2379,127.0.0.1:2380", v.HostString())

	_, err = NewURLsValue("not-a-url")
	require.Error(t, err)
}
