// Copyright 2021 PingCAP, Inc.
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

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	cerror "github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestJSONTimeMarshal(t *testing.T) {
	t.Parallel()

	tm := time.Date(2025, 6, 1, 12, 30, 45, 123000000, time.UTC)
	data, err := json.Marshal(JSONTime(tm))
	require.NoError(t, err)
	require.Equal(t, `"2025-06-01 12:30:45.123"`, string(data))
}

func TestJSONTimeUnmarshal(t *testing.T) {
	t.Parallel()

	var tm JSONTime
	require.NoError(t, json.Unmarshal([]byte(`"2025-06-01 12:30:45.123"`), &tm))
	expected := time.Date(2025, 6, 1, 12, 30, 45, 123000000, time.UTC)
	require.True(t, expected.Equal(time.Time(tm)))

	require.Error(t, json.Unmarshal([]byte(`"invalid"`), &tm))
	require.Error(t, json.Unmarshal([]byte(`123`), &tm))
}

func TestJSONTimeTextRoundTrip(t *testing.T) {
	t.Parallel()

	tm := time.Date(2025, 1, 2, 3, 4, 5, 6000000, time.UTC)
	data, err := JSONTime(tm).MarshalText()
	require.NoError(t, err)
	require.Equal(t, "2025-01-02 03:04:05.006", string(data))

	var parsed JSONTime
	require.NoError(t, parsed.UnmarshalText(data))
	require.True(t, tm.Equal(time.Time(parsed)))

	require.Error(t, parsed.UnmarshalText([]byte("bad-time")))
}

func TestNewHTTPError(t *testing.T) {
	t.Parallel()

	err := cerror.ErrAPIInvalidParam.GenWithStackByArgs()
	httpErr := NewHTTPError(err)
	require.Equal(t, err.Error(), httpErr.Error)
	code, ok := cerror.RFCCode(err)
	require.True(t, ok)
	require.Equal(t, string(code), httpErr.Code)
}

func TestIsHTTPBadRequestError(t *testing.T) {
	t.Parallel()

	require.False(t, IsHTTPBadRequestError(nil))
	require.True(t, IsHTTPBadRequestError(cerror.ErrAPIInvalidParam.GenWithStackByArgs()))
	require.True(t, IsHTTPBadRequestError(cerror.ErrChangeFeedNotExists.GenWithStackByArgs("cf")))
	require.False(t, IsHTTPBadRequestError(errors.New("some unrelated error")))
}

func TestWriteError(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	WriteError(rec, http.StatusBadRequest, errors.New("boom"))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "boom", rec.Body.String())
}

func TestWriteData(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	WriteData(rec, map[string]string{"hello": "world"})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	require.JSONEq(t, `{"hello":"world"}`, rec.Body.String())
}

func TestWriteDataUnsupportedType(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	// A channel cannot be marshaled into JSON, so the writer must fall back to
	// an HTTP 500 error response.
	WriteData(rec, map[string]interface{}{"ch": make(chan int)})
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}
