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

package replication_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
	"testing"
	"time"

	"github.com/FerretDB/wire/wirebson"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestBinaryUpgradeRollback(t *testing.T) {
	baseline := os.Getenv("PARROTDB_LAB_BASELINE")
	candidate := os.Getenv("PARROTDB_LAB_CANDIDATE")

	if baseline == "" && candidate == "" {
		t.Skip("set PARROTDB_LAB_BASELINE and PARROTDB_LAB_CANDIDATE to run the binary upgrade drill")
	}

	require.NotEmpty(t, baseline)
	require.NotEmpty(t, candidate)
	require.NotEqual(t, baseline, candidate)

	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()

	primaryURL := os.Getenv("PARROTDB_LAB_PRIMARY")
	primary := connect(t, ctx, primaryURL)
	waitFor(t, ctx, primary, `
		SELECT count(*) >= 1 FROM pg_stat_replication WHERE state = 'streaming' AND sync_state = 'quorum'
	`)

	stateDir := t.TempDir()
	const database = "parrotdb_upgrade"
	const collection = "orders"

	stages := []struct{ name, binary string }{
		{"baseline", baseline},
		{"upgrade", candidate},
		{"rollback", baseline},
	}

	for i, stage := range stages {
		if !t.Run(stage.name, func(t *testing.T) {
			client := startUpgradeServer(t, ctx, stage.binary, primaryURL, stateDir)
			db := client.Database(database)
			coll := db.Collection(collection)

			if i == 0 {
				create := rawBSON(t, wirebson.MustDocument("create", collection, "durability", "quorum"))
				require.NoError(t, db.RunCommand(ctx, create).Err())
			}

			for _, previous := range stages[:i] {
				filter := rawBSON(t, wirebson.MustDocument("phase", previous.name))
				require.NoError(t, coll.FindOne(ctx, filter).Err())
			}

			insert(t, ctx, coll, stage.name)

			var policy string
			require.NoError(t, primary.QueryRow(ctx, `
				SELECT durability FROM public.parrotdb_collection_durability
				WHERE database_name = $1 AND collection_name = $2
			`, database, collection).Scan(&policy))
			require.Equal(t, "quorum", policy)
		}) {
			return
		}
	}
}

// startUpgradeServer runs a standalone binary and waits for its TLS listener to open.
func startUpgradeServer(t *testing.T, ctx context.Context, binary, primaryURL, stateDir string) *mongo.Client {
	t.Helper()

	certDir := os.Getenv("PARROTDB_LAB_CERT_DIR")
	require.NotEmpty(t, certDir)
	caCert, err := os.ReadFile(filepath.Join(certDir, "ca.crt"))
	require.NoError(t, err)

	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(caCert))

	pgURL, err := url.Parse(primaryURL)
	require.NoError(t, err)
	password, ok := pgURL.User.Password()
	require.True(t, ok)

	dir := t.TempDir()
	dsnFile := filepath.Join(dir, "postgres-url")
	require.NoError(t, os.WriteFile(dsnFile, []byte(primaryURL), 0o600))

	logName := filepath.Join(dir, "server.log")
	logFile, err := os.Create(logName)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, logFile.Close()) })

	cmd := exec.CommandContext(ctx, binary,
		"--require-secure-transport", "--listen-addr=-", "--listen-tls=127.0.0.1:0",
		"--listen-tls-cert-file="+filepath.Join(certDir, "server.crt"),
		"--listen-tls-key-file="+filepath.Join(certDir, "server.key"),
		"--postgresql-url-file="+dsnFile, "--state-dir="+stateDir, "--telemetry=disable", "--debug-addr=-",
	)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		require.NoError(t, errors.Join(cmd.Process.Signal(syscall.SIGTERM), cmd.Wait()))
	})

	listener := regexp.MustCompile(`Listening on TLS (127\.0\.0\.1:[0-9]+)`)
	var addr string
	require.Eventually(t, func() bool {
		log, readErr := os.ReadFile(logName)
		if readErr != nil {
			t.Error(readErr)
			return false
		}

		match := listener.FindStringSubmatch(string(log))
		if len(match) == 0 {
			return false
		}

		addr = match[1]

		return true
	}, 10*time.Second, 50*time.Millisecond, "TLS listener did not open")

	return connectMongo(t, options.Client().
		ApplyURI("mongodb://"+addr+"/?tls=true").
		SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}).
		SetAuth(options.Credential{
			AuthMechanism: "SCRAM-SHA-256",
			AuthSource:    "admin",
			Username:      pgURL.User.Username(),
			Password:      password,
		}).
		SetRetryWrites(false))
}
