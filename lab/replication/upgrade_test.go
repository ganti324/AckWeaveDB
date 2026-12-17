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
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestBackendUpgradeRollback(t *testing.T) {
	stage := os.Getenv("PARROTDB_LAB_BACKEND_STAGE")
	switch stage {
	case "":
		t.Skip("run bash lab/replication/run.sh --backend-upgrade to start the backend upgrade drill")
	case "before", "upgraded", "restored":
	default:
		t.Fatalf("unknown backend upgrade stage %q", stage)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	const database = "parrotdb_backend_upgrade"
	const collection = "orders"
	const previousVersion = "0.106-0"
	const targetVersion = "0.107-0"

	dsn := os.Getenv("PARROTDB_LAB_PRIMARY")
	pg := connect(t, ctx, dsn)
	requireTLS(t, ctx, pg)
	var pgVersion int
	require.NoError(t, pg.QueryRow(ctx, "SELECT current_setting('server_version_num')::integer").Scan(&pgVersion))

	if stage == "upgraded" {
		require.Equal(t, 170012, pgVersion)
	} else {
		require.Equal(t, 170005, pgVersion)
	}

	requireDocumentDBVersion(t, ctx, pg, previousVersion)

	extensionVersion := previousVersion

	if stage == "upgraded" {
		_, err := pg.Exec(ctx, `
			BEGIN;
			ALTER EXTENSION documentdb_core UPDATE TO '0.107-0';
			ALTER EXTENSION documentdb UPDATE TO '0.107-0';
			COMMIT;
		`)
		require.NoError(t, err)
		requireDocumentDBVersion(t, ctx, pg, targetVersion)
		extensionVersion = targetVersion
	}

	db := mongoClient(t, dsn).Database(database)
	coll := db.Collection(collection)

	if stage == "before" {
		create := rawBSON(t, wirebson.MustDocument("create", collection, "durability", "local"))
		require.NoError(t, db.RunCommand(ctx, create).Err())
		_, err := coll.Indexes().CreateOne(ctx, mongo.IndexModel{
			Keys:    rawBSON(t, wirebson.MustDocument("phase", int32(1))),
			Options: options.Index().SetUnique(true),
		})
		require.NoError(t, err)
	} else {
		before := rawBSON(t, wirebson.MustDocument("phase", "before"))
		require.NoError(t, coll.FindOne(ctx, before).Err())
		_, err := coll.InsertOne(ctx, before)
		require.True(t, mongo.IsDuplicateKeyError(err), "restored index did not enforce uniqueness: %v", err)

		if stage == "restored" {
			err = coll.FindOne(ctx, rawBSON(t, wirebson.MustDocument("phase", "upgraded"))).Err()
			require.ErrorIs(t, err, mongo.ErrNoDocuments, "snapshot must not contain post-upgrade writes")
		}
	}

	var policy string
	require.NoError(t, pg.QueryRow(
		ctx, `
		SELECT durability FROM public.parrotdb_collection_durability
		WHERE database_name = $1 AND collection_name = $2
	`, database, collection,
	).Scan(&policy))
	require.Equal(t, "local", policy)
	insert(t, ctx, coll, stage)
	t.Logf("%s: verified data, unique index and local durability (server_version_num=%d, DocumentDB %s)",
		stage, pgVersion, extensionVersion)
}

func requireDocumentDBVersion(t *testing.T, ctx context.Context, pg *pgx.Conn, expected string) {
	t.Helper()

	rows, err := pg.Query(ctx, `
		SELECT extversion FROM pg_extension WHERE extname IN ('documentdb_core', 'documentdb')
	`)
	require.NoError(t, err)
	versions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	require.Equal(t, []string{expected, expected}, versions, "both DocumentDB extensions must match")
}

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
