// Copyright 2021 FerretDB Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/FerretDB/FerretDB/v2/internal/util/testutil"
)

func TestVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping in -short mode")
	}

	t.Parallel()

	ctx, cancel := context.WithTimeout(testutil.Ctx(t), 5*time.Second)
	t.Cleanup(cancel)

	bin := filepath.Join(testutil.BinDir, "ferretdb")

	cmd := exec.CommandContext(ctx, bin, "--version")
	b, err := cmd.Output()
	require.NoError(t, err)
	assert.Regexp(t, `version: v([0-9]+)\.([0-9]+)\.([0-9]+)`, string(b))
	assert.Regexp(t, `branch: \w+`, string(b))
	commit := regexp.MustCompile(`commit: ([0-9a-f]{40})`).FindStringSubmatch(string(b))
	require.Len(t, commit, 2)

	cmd = exec.CommandContext(ctx, "go", "version", "-m", bin)
	b, err = cmd.Output()
	require.NoError(t, err)
	revision := regexp.MustCompile(`vcs.revision=([0-9a-f]{40})`).FindStringSubmatch(string(b))
	require.NotEmpty(t, revision)
	require.Len(t, revision, 2)

	assert.Equal(t, commit[1], revision[1])
}

func TestDeps(t *testing.T) {
	t.Parallel()

	var res struct {
		Deps []string `json:"Deps"`
	}
	b, err := exec.Command("go", "list", "-json").Output()
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(b, &res))

	assert.NotContains(t, res.Deps, "testing", `package "testing" should not be imported by non-testing code`)
}

func TestValidatePostgreSQLTLS(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		dsn  string
		want string
	}{
		{
			name: "VerifiedTCP",
			dsn:  "postgres://db.test,replica.test/postgres?sslmode=verify-full",
		},
		{
			name: "PlaintextFallback",
			dsn:  "postgres://db.test/postgres?sslmode=prefer",
			want: "sslmode=verify-full",
		},
		{
			name: "EncryptionWithoutIdentity",
			dsn:  "postgres://db.test/postgres?sslmode=require",
			want: "sslmode=verify-full",
		},
		{
			name: "UnixFallback",
			dsn:  "postgres://db.test/postgres?sslmode=verify-full&host=db.test,%2Ftmp",
			want: "every PostgreSQL fallback",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := validatePostgreSQLTLS(tc.dsn)
			if tc.want == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.want)
			}
		})
	}
}

func TestValidateSecureTransport(t *testing.T) {
	original := cli

	t.Cleanup(func() { cli = original })

	cli.Auth = true
	cli.Mode = "normal"
	cli.Listen.Addr = "-"
	cli.Listen.TLS = "127.0.0.1:27018"
	cli.Listen.TLSCertFile = "server-cert.pem"
	cli.Listen.TLSKeyFile = "server-key.pem"
	cli.DebugAddr = "[::1]:8088"
	cli.PostgreSQLURL = "postgres://db.test/postgres?sslmode=verify-full"

	require.NoError(t, validateSecureTransport())

	cli.Auth = false

	require.ErrorContains(t, validateSecureTransport(), "authentication must be enabled")

	cli.Auth = true
	cli.Listen.Addr = "127.0.0.1:27017"

	require.ErrorContains(t, validateSecureTransport(), "--listen-addr must be disabled")

	cli.Listen.Addr = "-"
	cli.Listen.DataAPIAddr = ":8080"

	require.ErrorContains(t, validateSecureTransport(), "--listen-data-api-addr must be disabled")

	cli.Listen.DataAPIAddr = "-"
	cli.DebugAddr = ":8088"

	require.ErrorContains(t, validateSecureTransport(), "--debug-addr must use a loopback IP")
}
