// SPDX-License-Identifier: Apache-2.0

package replication_test

import (
	"context"
	"net/url"
	"os"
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

	primary := connect(t, ctx, primaryURL)
	a := connect(t, ctx, os.Getenv("PARROTDB_LAB_REPLICA_A"))
	b := connect(t, ctx, os.Getenv("PARROTDB_LAB_REPLICA_B"))
	waitFor(t, ctx, primary, `
		SELECT count(*) = 2 FROM pg_stat_replication
		WHERE application_name IN ('replica_a', 'replica_b') AND state = 'streaming' AND sync_state = 'quorum'
	`)

	async := collection(t, primaryURL, "local")
	quorum := collection(t, primaryURL, "remote_apply")

	insert(t, ctx, async, "warmup-local")
	insert(t, ctx, quorum, "warmup-quorum")
	var localTimes, quorumTimes []time.Duration
	for range 25 {
		localTimes = append(localTimes, insert(t, ctx, async, "benchmark-local"))
		quorumTimes = append(quorumTimes, insert(t, ctx, quorum, "benchmark-quorum"))
	}
	slices.Sort(localTimes)
	slices.Sort(quorumTimes)
	t.Logf("healthy sequential MongoDB inserts, median of %d: local=%s quorum=%s",
		len(localTimes), localTimes[len(localTimes)/2], quorumTimes[len(quorumTimes)/2])

	pauseReplay(t, ctx, a)
	t.Logf("quorum acknowledged with replica A paused: %s", insert(t, ctx, quorum, "one-available"))

	pauseReplay(t, ctx, b)
	t.Logf("local acknowledged with both replicas paused: %s", insert(t, ctx, async, "both-paused-local"))

	doc := bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "phase", Value: "both-paused-quorum"}}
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
		t.Fatalf("quorum insert returned with both replicas paused: %v", err)
	default:
		t.Log("PostgreSQL reports the pending MongoDB insert is waiting on synchronous replication")
	}

	_, err := b.Exec(ctx, "SELECT pg_wal_replay_resume()")
	require.NoError(t, err)
	select {
	case err := <-result:
		require.NoError(t, err)
		t.Log("pending quorum insert acknowledged after replica B resumed replay")
	case <-ctx.Done():
		t.Fatal("quorum insert did not complete after replica B resumed")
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

func collection(t *testing.T, primaryURL, policy string) *mongo.Collection {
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
	return client.Database("parrotdb_lab").Collection("writes")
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

func pauseReplay(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	_, err := conn.Exec(ctx, "SELECT pg_wal_replay_pause()")
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := conn.Exec(ctx, "SELECT pg_wal_replay_resume()")
		require.NoError(t, err)
	})
	waitFor(t, ctx, conn, "SELECT pg_get_wal_replay_pause_state() = 'paused'")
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
