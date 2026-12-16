// SPDX-License-Identifier: Apache-2.0

package replication_test

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/FerretDB/FerretDB/v2/ferretdb"
)

func TestWriteAcknowledgments(t *testing.T) {
	primaryURL := os.Getenv("PARROTDB_LAB_PRIMARY")
	if primaryURL == "" {
		t.Skip("run bash lab/replication/run.sh to start the disposable cluster")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()

	project := os.Getenv("PARROTDB_LAB_PROJECT")
	require.NotEmpty(t, project)
	root := os.Getenv("PARROTDB_LAB_ROOT")
	require.NotEmpty(t, root)
	primary := connect(t, ctx, primaryURL)
	waitFor(t, ctx, primary, `
		SELECT count(*) = 2 FROM pg_stat_replication
		WHERE application_name IN ('replica_a', 'replica_b') AND state = 'streaming' AND sync_state = 'quorum'
	`)

	policies := map[string]string{
		"local_writes":  "local",
		"quorum_writes": "remote_apply",
	}
	collections := make(map[string]*mongo.Collection, len(policies))
	for name, policy := range policies {
		collections[name] = collection(t, primaryURL, policy, name)
	}
	local := collections["local_writes"]
	quorum := collections["quorum_writes"]

	insert(t, ctx, local, "warmup-local")
	insert(t, ctx, quorum, "warmup-quorum")
	var localTimes, quorumTimes []time.Duration
	for range 25 {
		localTimes = append(localTimes, insert(t, ctx, local, "benchmark-local"))
		quorumTimes = append(quorumTimes, insert(t, ctx, quorum, "benchmark-quorum"))
	}
	slices.Sort(localTimes)
	slices.Sort(quorumTimes)
	t.Logf("healthy sequential MongoDB inserts, median of %d: local_writes=%s quorum_writes=%s",
		len(localTimes), localTimes[len(localTimes)/2], quorumTimes[len(quorumTimes)/2])

	stopReplica(t, ctx, project, root, "replica-a")
	waitFor(t, ctx, primary, `
		SELECT count(*) = 1 FROM pg_stat_replication
		WHERE application_name = 'replica_b' AND state = 'streaming' AND sync_state = 'quorum'
	`)
	t.Logf("quorum collection acknowledged with replica A stopped: %s", insert(t, ctx, quorum, "one-replica"))

	stopReplica(t, ctx, project, root, "replica-b")
	waitFor(t, ctx, primary, `
		SELECT count(*) = 0 FROM pg_stat_replication
		WHERE application_name IN ('replica_a', 'replica_b') AND state = 'streaming'
	`)
	t.Logf("local collection acknowledged with both replicas stopped: %s", insert(t, ctx, local, "both-replicas-stopped"))

	doc := bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "phase", Value: "both-replicas-stopped-quorum"}}
	result := make(chan error, 1)
	go func() {
		_, err := quorum.InsertOne(ctx, doc)
		result <- err
	}()
	waitFor(t, ctx, primary, `
		SELECT EXISTS (
			SELECT FROM pg_stat_activity WHERE application_name = 'FerretDB' AND wait_event = 'SyncRep'
		)
	`)
	select {
	case err := <-result:
		t.Fatalf("quorum insert returned while both replicas were stopped: %v", err)
	default:
		t.Log("PostgreSQL reports the pending quorum-collection insert is waiting on synchronous replication")
	}

	startReplica(t, ctx, project, root, "replica-b")
	waitFor(t, ctx, primary, `
		SELECT count(*) = 1 FROM pg_stat_replication
		WHERE application_name = 'replica_b' AND state = 'streaming' AND sync_state = 'quorum'
	`)
	select {
	case err := <-result:
		require.NoError(t, err)
		t.Log("pending quorum insert acknowledged after replica B restarted and rejoined")
	case <-ctx.Done():
		t.Fatal("quorum insert did not complete after replica B restarted")
	}
}

func connect(t *testing.T, ctx context.Context, dsn string) *pgx.Conn {
	t.Helper()
	require.NotEmpty(t, dsn)
	conn, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, conn.Close(ctx))
	})
	return conn
}

func collection(t *testing.T, primaryURL, policy, name string) *mongo.Collection {
	t.Helper()
	u, err := url.Parse(primaryURL)
	require.NoError(t, err)
	q := u.Query()
	q.Set("synchronous_commit", policy)
	q.Set("pool_min_conns", "0")
	u.RawQuery = q.Encode()

	disabled := false
	f, err := ferretdb.New(&ferretdb.Config{
		PostgreSQLURL: u.String(),
		ListenAddr:    "127.0.0.1:0",
		StateDir:      t.TempDir(),
		Telemetry:     &disabled,
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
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
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, client.Disconnect(ctx))
	})
	return client.Database("parrotdb_lab").Collection(name)
}

func insert(t *testing.T, ctx context.Context, coll *mongo.Collection, phase string) time.Duration {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	_, err := coll.InsertOne(ctx, bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "phase", Value: phase}})
	require.NoError(t, err, "%s", phase)
	return time.Since(start)
}

func stopReplica(t *testing.T, ctx context.Context, project, root, service string) {
	t.Helper()
	compose(t, ctx, project, root, "stop", service)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		compose(t, ctx, project, root, "start", service)
	})
}

func startReplica(t *testing.T, ctx context.Context, project, root, service string) {
	t.Helper()
	compose(t, ctx, project, root, "start", service)
}

func compose(t *testing.T, ctx context.Context, project, root string, args ...string) {
	t.Helper()
	commandArgs := []string{
		"compose", "--project-name", project,
		"--file", filepath.Join(root, "lab", "replication", "compose.yml"),
	}
	commandArgs = append(commandArgs, args...)
	output, err := exec.CommandContext(ctx, "docker", commandArgs...).CombinedOutput()
	require.NoError(t, err, "docker compose %v failed: %s", args, output)
}

func waitFor(t *testing.T, ctx context.Context, conn *pgx.Conn, query string) {
	t.Helper()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		var ok bool
		require.NoError(t, conn.QueryRow(ctx, query).Scan(&ok))
		if ok {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("condition did not become true: %s", query)
		case <-ticker.C:
		}
	}
}
