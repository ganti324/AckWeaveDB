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

package failover_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FerretDB/wire/wirebson"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/FerretDB/FerretDB/v2/ferretdb"
)

func TestPatroniFailover(t *testing.T) {
	primaryURL := os.Getenv("PARROTDB_FAILOVER_PRIMARY")
	if primaryURL == "" {
		t.Skip("run bash lab/failover/run.sh to start the disposable HA cluster")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()

	project := os.Getenv("PARROTDB_FAILOVER_PROJECT")
	root := os.Getenv("PARROTDB_FAILOVER_ROOT")

	require.NotEmpty(t, project)
	require.NotEmpty(t, root)

	restURLs := map[string]string{
		"primary":   os.Getenv("PARROTDB_FAILOVER_REST_PRIMARY"),
		"replica-a": os.Getenv("PARROTDB_FAILOVER_REST_REPLICA_A"),
		"replica-b": os.Getenv("PARROTDB_FAILOVER_REST_REPLICA_B"),
	}
	for service, restURL := range restURLs {
		require.NotEmpty(t, restURL, "missing Patroni REST URL for %s", service)
	}

	client := mongoClient(t, primaryURL)
	db := client.Database("parrotdb_failover")
	require.NoError(t, db.RunCommand(ctx, rawBSON(t, wirebson.MustDocument(
		"create", "acknowledged",
		"durability", "quorum",
	))).Err())

	initialLeader := waitForLeader(t, ctx, restURLs, "")
	waitForSyncStandby(t, ctx, restURLs)
	docID := bson.NewObjectID()
	require.NoError(t, insertWithMajority(ctx, db, docID, "before-failover"))

	killService(t, ctx, project, root, initialLeader)
	newLeader := waitForLeader(t, ctx, restURLs, initialLeader)
	waitForWritablePrimary(t, ctx, primaryURL)
	t.Logf("Patroni promoted %s after primary %s was killed", newLeader, initialLeader)

	coll := db.Collection("acknowledged")
	waitForRead(t, ctx, coll, docID)
	promotedWrite := bson.NewObjectID()
	require.NoError(t, insertWithMajority(ctx, db, promotedWrite, "after-promotion"))

	startService(t, ctx, project, root, initialLeader)
	addr := runCompose(t, ctx, project, root, "port", initialLeader, "8008")
	restURLs[initialLeader] = "http://" + strings.TrimSpace(addr)
	require.Equal(t, newLeader, waitForLeader(t, ctx, restURLs, ""))
	waitForStreamingStandby(t, ctx, primaryURL, patroniMemberName(initialLeader))

	t.Log("the former primary rejoined as a standby; only one Patroni member reports the primary role")

	partitionWrite := testLeaderPartition(t, db, promotedWrite, newLeader, primaryURL, project, root, restURLs)
	testQuorumLoss(t, db, partitionWrite, primaryURL, project, root, restURLs)
}

func testLeaderPartition(
	t *testing.T, db *mongo.Database, acknowledged bson.ObjectID, leader, primaryURL, project, root string,
	restURLs map[string]string,
) bson.ObjectID {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	container := strings.TrimSpace(runCompose(t, ctx, project, root, "ps", "-q", leader))
	require.NotEmpty(t, container)

	setNetwork := func(action string) {
		t.Helper()
		output, err := exec.CommandContext(ctx, "docker", "network", action, project+"_dcs", container).CombinedOutput()
		require.NoError(t, err, "docker network %s: %s", action, output)
	}

	setNetwork("disconnect")
	replacement := waitForLeader(t, ctx, restURLs, leader)
	assertNotWritable(t, ctx, project, root, leader)
	waitForWritablePrimary(t, ctx, primaryURL)
	waitForSyncStandby(t, ctx, restURLs)

	waitForRead(t, ctx, db.Collection("acknowledged"), acknowledged)
	partitionWrite := bson.NewObjectID()
	require.NoError(t, insertWithMajority(ctx, db, partitionWrite, "during-leader-partition"))
	assertNotWritable(t, ctx, project, root, leader)
	t.Logf("%s accepted a majority write while %s was disconnected from etcd and not writable", replacement, leader)

	setNetwork("connect")
	waitForStreamingStandby(t, ctx, primaryURL, patroniMemberName(leader))
	require.Equal(t, replacement, waitForLeader(t, ctx, restURLs, ""))
	waitForRead(t, ctx, db.Collection("acknowledged"), partitionWrite)

	return partitionWrite
}

func testQuorumLoss(
	t *testing.T, db *mongo.Database, acknowledged bson.ObjectID, primaryURL, project, root string, restURLs map[string]string,
) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	runCompose(t, ctx, project, root, "kill", "-s", "SIGKILL", "etcd-a", "etcd-b")
	waitForNoPrimary(t, ctx, restURLs)

	for service := range restURLs {
		assertNotWritable(t, ctx, project, root, service)
	}

	failedWrite := bson.NewObjectID()
	writeCtx, cancelWrite := context.WithTimeout(ctx, 5*time.Second)
	err := db.RunCommand(writeCtx, rawBSON(t, wirebson.MustDocument(
		"insert", "acknowledged",
		"documents", wirebson.MustArray(wirebson.MustDocument("_id", wirebson.ObjectID(failedWrite))),
		"writeConcern", wirebson.MustDocument("w", int32(1)),
	))).Err()

	cancelWrite()
	require.Error(t, err, "AckWeaveDB acknowledged a write without an etcd quorum")
	t.Log("no PostgreSQL node was writable and AckWeaveDB did not acknowledge a local write without an etcd quorum")

	runCompose(t, ctx, project, root, "start", "etcd-a", "etcd-b")
	leader := waitForLeader(t, ctx, restURLs, "")
	waitForWritablePrimary(t, ctx, primaryURL)
	waitForSyncStandby(t, ctx, restURLs)
	coll := db.Collection("acknowledged")
	waitForRead(t, ctx, coll, acknowledged)
	err = coll.FindOne(ctx, rawBSON(t, wirebson.MustDocument("_id", wirebson.ObjectID(failedWrite)))).Err()
	require.ErrorIs(t, err, mongo.ErrNoDocuments)
	require.NoError(t, insertWithMajority(ctx, db, bson.NewObjectID(), "after-quorum-returned"))
	t.Logf("%s resumed writes after etcd quorum returned and retained the previously acknowledged write", leader)
}

func assertNotWritable(t *testing.T, ctx context.Context, project, root, service string) {
	t.Helper()
	runCompose(t, ctx, project, root, "exec", "-T", "-u", "postgres", service, "sh", "-ec", `
		if /usr/lib/postgresql/17/bin/pg_ctl status -D "$PATRONI_POSTGRESQL_DATA_DIR"; then
			test "$(psql -XAt -d postgres -c 'SELECT pg_is_in_recovery()')" = t
		else
			test "$?" -eq 3
		fi
	`)
}

func waitForNoPrimary(t *testing.T, ctx context.Context, restURLs map[string]string) {
	t.Helper()

	client := &http.Client{Timeout: time.Second}

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		var lastErr error

		for service, restURL := range restURLs {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, restURL+"/primary", nil)
			require.NoError(t, err)

			resp, err := client.Do(req)
			if err != nil {
				lastErr = err
				break
			}

			_ = resp.Body.Close()

			if resp.StatusCode != http.StatusServiceUnavailable {
				lastErr = fmt.Errorf("%s returned %s", service, resp.Status)
				break
			}
		}

		if lastErr == nil {
			return
		}

		select {
		case <-ctx.Done():
			t.Fatalf("waiting for all Patroni members to reject primary traffic: %v (last error: %v)", ctx.Err(), lastErr)
		case <-ticker.C:
		}
	}
}

func mongoClient(t *testing.T, primaryURL string) *mongo.Client {
	t.Helper()

	u, err := url.Parse(primaryURL)
	require.NoError(t, err)
	q := u.Query()
	q.Set("synchronous_commit", "local")
	q.Set("pool_min_conns", "0")
	q.Set("pool_max_conns", "1")
	u.RawQuery = q.Encode()

	disabled := false
	f, err := ferretdb.New(&ferretdb.Config{
		PostgreSQLURL: u.String(),
		ListenAddr:    "127.0.0.1:0",
		StateDir:      t.TempDir(),
		Telemetry:     &disabled,
	})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)
		f.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	client, err := mongo.Connect(options.Client().ApplyURI(f.MongoDBURI()).SetRetryWrites(false))
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer cancelCleanup()
		require.NoError(t, client.Disconnect(cleanupCtx))
	})

	return client
}

func insertWithMajority(ctx context.Context, db *mongo.Database, id bson.ObjectID, phase string) error {
	cmd, err := wirebson.MustDocument(
		"insert", "acknowledged",
		"documents", wirebson.MustArray(wirebson.MustDocument("_id", wirebson.ObjectID(id), "phase", phase)),
		"writeConcern", wirebson.MustDocument("w", "majority"),
	).Encode()
	if err != nil {
		return err
	}

	return db.RunCommand(ctx, bson.Raw(cmd)).Err()
}

func waitForLeader(t *testing.T, ctx context.Context, restURLs map[string]string, previous string) string {
	t.Helper()

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		leader := currentLeader(restURLs)
		if leader != "" && leader != previous {
			return leader
		}

		select {
		case <-ctx.Done():
			t.Fatalf("waiting for Patroni primary; last leader %q: %v", leader, ctx.Err())
		case <-ticker.C:
		}
	}
}

func waitForWritablePrimary(t *testing.T, ctx context.Context, dsn string) {
	t.Helper()

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	var lastErr error

	for {
		conn, err := pgx.Connect(ctx, dsn)
		if err == nil {
			var inRecovery bool
			err = conn.QueryRow(ctx, "SELECT pg_is_in_recovery()").Scan(&inRecovery)
			closeErr := conn.Close(ctx)

			if err == nil && !inRecovery {
				if closeErr != nil {
					t.Logf("closing writable-primary probe: %v", closeErr)
				}

				return
			}

			lastErr = errors.Join(err, closeErr)
			if lastErr == nil {
				lastErr = errors.New("PostgreSQL is still in recovery")
			}
		} else {
			lastErr = err
		}

		select {
		case <-ctx.Done():
			t.Fatalf("waiting for writable PostgreSQL primary: %v (last error: %v)", ctx.Err(), lastErr)
		case <-ticker.C:
		}
	}
}

func currentLeader(restURLs map[string]string) string {
	var leaders []string
	client := &http.Client{Timeout: time.Second}

	for service, restURL := range restURLs {
		req, err := http.NewRequest(http.MethodGet, restURL+"/primary", nil)
		if err != nil {
			continue
		}

		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		_ = resp.Body.Close()

		if resp.StatusCode == http.StatusOK {
			leaders = append(leaders, service)
		}
	}

	if len(leaders) != 1 {
		return ""
	}

	return leaders[0]
}

func waitForSyncStandby(t *testing.T, ctx context.Context, restURLs map[string]string) {
	t.Helper()

	type cluster struct {
		Members []struct {
			Role  string `json:"role"`
			State string `json:"state"`
		} `json:"members"`
	}

	client := &http.Client{Timeout: time.Second}

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		for _, restURL := range restURLs {
			resp, err := client.Get(restURL + "/cluster")
			if err != nil {
				continue
			}

			var status cluster
			err = json.NewDecoder(resp.Body).Decode(&status)
			_ = resp.Body.Close()

			if err != nil {
				continue
			}

			for _, member := range status.Members {
				if member.Role == "sync_standby" && member.State == "streaming" {
					return
				}
			}
		}

		select {
		case <-ctx.Done():
			t.Fatalf("waiting for a streaming synchronous standby: %v", ctx.Err())
		case <-ticker.C:
		}
	}
}

func waitForRead(t *testing.T, ctx context.Context, coll *mongo.Collection, id bson.ObjectID) {
	t.Helper()

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		err := coll.FindOne(ctx, rawBSON(t, wirebson.MustDocument("_id", wirebson.ObjectID(id)))).Err()
		if err == nil {
			return
		}

		if errors.Is(err, mongo.ErrNoDocuments) {
			t.Fatalf("majority-acknowledged document %s was lost after promotion", id)
		}

		select {
		case <-ctx.Done():
			t.Fatalf("AckWeaveDB did not recover its PostgreSQL connection: %v (last error: %v)", ctx.Err(), err)
		case <-ticker.C:
		}
	}
}

func waitForStreamingStandby(t *testing.T, ctx context.Context, dsn, member string) {
	t.Helper()

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		conn, err := pgx.Connect(ctx, dsn)
		if err == nil {
			var streaming bool
			err = conn.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT FROM pg_stat_replication
					WHERE application_name = $1 AND state = 'streaming'
				)
			`, member).Scan(&streaming)
			_ = conn.Close(t.Context())

			if err == nil && streaming {
				return
			}
		}

		select {
		case <-ctx.Done():
			t.Fatalf("former primary %q did not rejoin as a streaming standby: %v", member, ctx.Err())
		case <-ticker.C:
		}
	}
}

func patroniMemberName(service string) string {
	switch service {
	case "replica-a":
		return "replica_a"
	case "replica-b":
		return "replica_b"
	default:
		return service
	}
}

func killService(t *testing.T, ctx context.Context, project, root, service string) {
	t.Helper()
	runCompose(t, ctx, project, root, "kill", "-s", "SIGKILL", service)
}

func startService(t *testing.T, ctx context.Context, project, root, service string) {
	t.Helper()
	runCompose(t, ctx, project, root, "start", service)
}

func runCompose(t *testing.T, ctx context.Context, project, root string, args ...string) string {
	t.Helper()
	commandArgs := []string{
		"compose", "--project-name", project,
		"--file", filepath.Join(root, "lab", "failover", "compose.yml"),
	}
	commandArgs = append(commandArgs, args...)

	output, err := exec.CommandContext(ctx, "docker", commandArgs...).CombinedOutput()
	require.NoError(t, err, "%s", output)

	if len(output) != 0 {
		t.Logf("docker compose %s: %s", args[0], output)
	}

	return string(output)
}

func rawBSON(t testing.TB, doc *wirebson.Document) bson.Raw {
	t.Helper()
	raw, err := doc.Encode()
	require.NoError(t, err)

	return bson.Raw(raw)
}
