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

package config

import (
	"net/url"
	"testing"

	"github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestParseSinkProtocolFromString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input    string
		expected Protocol
	}{
		{"default", ProtocolOpen},
		{"canal", ProtocolCanal},
		{"avro", ProtocolAvro},
		{"flat-avro", ProtocolAvro},
		{"maxwell", ProtocolMaxwell},
		{"canal-json", ProtocolCanalJSON},
		{"craft", ProtocolCraft},
		{"open-protocol", ProtocolOpen},
		{"csv", ProtocolCsv},
		{"debezium", ProtocolDebezium},
		{"debezium-avro", ProtocolDebeziumAvro},
		{"simple", ProtocolSimple},
		{"CANAL", ProtocolCanal},
		{"Canal-JSON", ProtocolCanalJSON},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.input, func(t *testing.T) {
			t.Parallel()
			got, err := ParseSinkProtocolFromString(tt.input)
			require.NoError(t, err)
			require.Equal(t, tt.expected, got)
		})
	}
}

func TestParseSinkProtocolFromStringUnknown(t *testing.T) {
	t.Parallel()

	_, err := ParseSinkProtocolFromString("not-a-protocol")
	require.Error(t, err)
	require.True(t, errors.ErrSinkUnknownProtocol.Equal(err))
}

func TestProtocolStringRoundTrip(t *testing.T) {
	t.Parallel()

	protocols := []struct {
		protocol Protocol
		str      string
	}{
		{ProtocolDefault, "default"},
		{ProtocolCanal, "canal"},
		{ProtocolAvro, "avro"},
		{ProtocolMaxwell, "maxwell"},
		{ProtocolCanalJSON, "canal-json"},
		{ProtocolCraft, "craft"},
		{ProtocolOpen, "open-protocol"},
		{ProtocolCsv, "csv"},
		{ProtocolDebezium, "debezium"},
		{ProtocolSimple, "simple"},
		{ProtocolDebeziumAvro, "debezium-avro"},
	}
	for _, tt := range protocols {
		tt := tt
		t.Run(tt.str, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.str, tt.protocol.String())
		})
	}
}

func TestProtocolIsBatchEncode(t *testing.T) {
	t.Parallel()

	require.True(t, ProtocolOpen.IsBatchEncode())
	require.True(t, ProtocolCanal.IsBatchEncode())
	require.True(t, ProtocolMaxwell.IsBatchEncode())
	require.True(t, ProtocolCraft.IsBatchEncode())
	require.False(t, ProtocolAvro.IsBatchEncode())
	require.False(t, ProtocolCsv.IsBatchEncode())
}

func TestSchemeHelpers(t *testing.T) {
	t.Parallel()

	require.True(t, IsMQScheme(KafkaScheme))
	require.True(t, IsMQScheme(KafkaSSLScheme))
	require.True(t, IsMQScheme(PulsarScheme))
	require.True(t, IsMQScheme(PulsarHTTPScheme))
	require.False(t, IsMQScheme(MySQLScheme))

	require.True(t, IsMySQLCompatibleScheme(MySQLScheme))
	require.True(t, IsMySQLCompatibleScheme(TiDBSSLScheme))
	require.False(t, IsMySQLCompatibleScheme(PostgresScheme))

	require.True(t, IsSQLTargetScheme(PostgresScheme))
	require.True(t, IsSQLTargetScheme(OracleScheme))
	require.True(t, IsSQLTargetScheme(YashanAliasScheme))
	require.False(t, IsSQLTargetScheme(MySQLScheme))

	require.True(t, IsStorageScheme(FileScheme))
	require.True(t, IsStorageScheme(S3Scheme))
	require.True(t, IsStorageScheme(CloudStorageNoopScheme))
	require.False(t, IsStorageScheme(KafkaScheme))

	require.True(t, IsPulsarScheme(PulsarSSLScheme))
	require.False(t, IsPulsarScheme(KafkaScheme))

	require.True(t, IsBlackHoleScheme(BlackHoleScheme))
	require.False(t, IsBlackHoleScheme(MySQLScheme))

	require.True(t, IsPulsarSupportedProtocols(ProtocolCanalJSON))
	require.False(t, IsPulsarSupportedProtocols(ProtocolOpen))
}

func TestGetScheme(t *testing.T) {
	t.Parallel()

	u, err := url.Parse("KAFKA://host:9092/topic")
	require.NoError(t, err)
	require.Equal(t, "kafka", GetScheme(u))
}

func TestParseOracleStrictOption(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		rawQuery     string
		oracleTarget bool
		expectStrict bool
		expectErr    bool
	}{
		{name: "empty", rawQuery: "", oracleTarget: false, expectStrict: false},
		{name: "true", rawQuery: "oracle-strict=true", oracleTarget: true, expectStrict: true},
		{name: "false", rawQuery: "oracle-strict=false", oracleTarget: true, expectStrict: false},
		{name: "other params ignored", rawQuery: "foo=bar", oracleTarget: false, expectStrict: false},
		{name: "invalid value", rawQuery: "oracle-strict=yes", oracleTarget: true, expectErr: true},
		{name: "uppercase key", rawQuery: "Oracle-strict=true", oracleTarget: true, expectErr: true},
		{name: "requires oracle target", rawQuery: "oracle-strict=true", oracleTarget: false, expectErr: true},
		{name: "duplicate", rawQuery: "oracle-strict=true&oracle-strict=false", oracleTarget: true, expectErr: true},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			strict, problem := parseOracleStrictOption(tt.rawQuery, tt.oracleTarget)
			if tt.expectErr {
				require.NotEmpty(t, problem)
				return
			}
			require.Empty(t, problem)
			require.Equal(t, tt.expectStrict, strict)
		})
	}
}

func TestOracleStrictMode(t *testing.T) {
	t.Parallel()

	u, err := url.Parse("oracle://user:pass@host:1521/db?oracle-strict=true")
	require.NoError(t, err)
	strict, err := OracleStrictMode(u)
	require.NoError(t, err)
	require.True(t, strict)

	u, err = url.Parse("mysql://user:pass@host:3306/db?oracle-strict=true")
	require.NoError(t, err)
	_, err = OracleStrictMode(u)
	require.Error(t, err)
	require.True(t, errors.ErrSinkURIInvalid.Equal(err))
}
