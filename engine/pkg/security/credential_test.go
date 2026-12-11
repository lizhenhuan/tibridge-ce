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

package security

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRedactInfoLogTypeUnmarshalTOML(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		input     interface{}
		expected  RedactInfoLogType
		expectErr bool
	}{
		{name: "bool true", input: true, expected: "ON"},
		{name: "bool false", input: false, expected: "OFF"},
		{name: "string on", input: "on", expected: "ON"},
		{name: "string marker", input: "marker", expected: "MARKER"},
		{name: "string off", input: "off", expected: "OFF"},
		{name: "string enable", input: "enable", expected: "ON"},
		{name: "invalid string", input: "bogus", expectErr: true},
		{name: "wrong type", input: 123, expectErr: true},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var r RedactInfoLogType
			err := r.UnmarshalTOML(tt.input)
			if tt.expectErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.expected, r)
		})
	}
}

func TestRedactInfoLogTypeUnmarshalJSON(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		input     string
		expected  RedactInfoLogType
		expectErr bool
	}{
		{name: "bool true", input: "true", expected: "ON"},
		{name: "bool false", input: "false", expected: "OFF"},
		{name: "string marker", input: `"marker"`, expected: "MARKER"},
		{name: "invalid string", input: `"bogus"`, expectErr: true},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var r RedactInfoLogType
			err := r.UnmarshalJSON([]byte(tt.input))
			if tt.expectErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.expected, r)
		})
	}
}

func TestRedactInfoLogTypeMarshalJSON(t *testing.T) {
	t.Parallel()

	data, err := json.Marshal(RedactInfoLogType("MARKER"))
	require.NoError(t, err)
	require.Equal(t, `"MARKER"`, string(data))
}

func TestRedactInfoLogTypeString(t *testing.T) {
	t.Parallel()

	require.Equal(t, "ON", RedactInfoLogType("ON").String())
}

func TestCredentialIsTLSEnabled(t *testing.T) {
	t.Parallel()

	require.False(t, (&Credential{}).IsTLSEnabled())
	require.False(t, (&Credential{CAPath: "ca", CertPath: "cert"}).IsTLSEnabled())
	require.True(t, (&Credential{CAPath: "ca", CertPath: "cert", KeyPath: "key"}).IsTLSEnabled())
}

func TestCredentialIsEmpty(t *testing.T) {
	t.Parallel()

	require.True(t, (&Credential{}).IsEmpty())
	require.True(t, (&Credential{CertAllowedCN: []string{"cn"}}).IsEmpty())
	require.False(t, (&Credential{CAPath: "ca"}).IsEmpty())
}

func TestCredentialPDSecurityOption(t *testing.T) {
	t.Parallel()

	cred := &Credential{CAPath: "ca", CertPath: "cert", KeyPath: "key"}
	opt := cred.PDSecurityOption()
	require.Equal(t, "ca", opt.CAPath)
	require.Equal(t, "cert", opt.CertPath)
	require.Equal(t, "key", opt.KeyPath)
}

func TestCredentialValueScan(t *testing.T) {
	t.Parallel()

	cred := &Credential{CAPath: "ca", CertPath: "cert", KeyPath: "key", MTLS: true}
	value, err := cred.Value()
	require.NoError(t, err)

	var decoded Credential
	require.NoError(t, decoded.Scan([]byte(value.([]byte))))
	require.Equal(t, *cred, decoded)

	// Scan rejects non []byte values.
	require.Error(t, decoded.Scan("not-bytes"))
}

func TestToTLSConfigWithVerifyEmptyCA(t *testing.T) {
	t.Parallel()

	cfg, err := ToTLSConfigWithVerify("", "", "", nil, false)
	require.NoError(t, err)
	require.Nil(t, cfg)
}

func TestCredentialToTLSConfigEmpty(t *testing.T) {
	t.Parallel()

	cfg, err := (&Credential{}).ToTLSConfig()
	require.NoError(t, err)
	require.Nil(t, cfg)
}

func TestCredentialToTLSConfigWithVerifyEmpty(t *testing.T) {
	t.Parallel()

	cfg, err := (&Credential{}).ToTLSConfigWithVerify()
	require.NoError(t, err)
	require.Nil(t, cfg)
}

func TestCredentialToGRPCDialOptionInsecure(t *testing.T) {
	t.Parallel()

	opt, err := (&Credential{}).ToGRPCDialOption()
	require.NoError(t, err)
	require.NotNil(t, opt)
}

func TestCredentialAddSelfCommonNameEmpty(t *testing.T) {
	t.Parallel()

	cred := &Credential{}
	require.NoError(t, cred.AddSelfCommonName())
	require.Empty(t, cred.CertAllowedCN)
}

func TestCredentialAddSelfCommonNameMissingFile(t *testing.T) {
	t.Parallel()

	cred := &Credential{CertPath: "/nonexistent/path/cert.pem"}
	require.Error(t, cred.AddSelfCommonName())
}
