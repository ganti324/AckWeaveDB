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

	client := mongoClient(t, primaryURL)
	db := client.Database("parrotdb_lab")

	err := db.RunCommand(ctx, bson.D{
		{Key: "create", Value: "invalid_policy"},
		{Key: "durability", Value: "best-effort"},
	}).Err()
	require.Error(t, err)
	collections, err := db.ListCollectionNames(ctx, bson.D{{Key: "name", Value: "invalid_policy"}})
	require.NoError(t, err)
	require.Empty(t, collections)
	require.NoError(t, db.CreateCollection(ctx, "default_writes"))
	insert(t, ctx, db.Collection("default_writes"), "before-policy-table")

	policies := map[string]string{
		"local_writes":  "local",
		"quorum_writes": "quorum",
	}
	for name, policy := range policies {
		require.NoError(t, db.RunCommand(ctx, bson.D{
			{Key: "create", Value: name},
			{Key: "durability", Value: policy},
		}).Err())
	}
	var storedPolicy string
	require.NoError(t, primary.QueryRow(ctx, `
		SELECT durability FROM public.parrotdb_collection_durability
		WHERE database_name = 'parrotdb_lab' AND collection_name = 'quorum_writes'
	`).Scan(&storedPolicy))
	require.Equal(t, "quorum", storedPolicy)

	admin := client.Database("admin")
	require.NoError(t, admin.RunCommand(ctx, bson.D{
		{Key: "renameCollection", Value: "parrotdb_lab.quorum_writes"},
		{Key: "to", Value: "parrotdb_lab.quorum_renamed"},
	}).Err())
	require.NoError(t, primary.QueryRow(ctx, `
		SELECT durability FROM public.parrotdb_collection_durability
		WHERE database_name = 'parrotdb_lab' AND collection_name = 'quorum_renamed'
	`).Scan(&storedPolicy))
	require.Equal(t, "quorum", storedPolicy)

	local := db.Collection("local_writes")
	quorum := db.Collection("quorum_renamed")
	defaultCollection := db.Collection("default_writes")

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

	_, err = quorum.InsertOne(ctx, bson.D{{Key: "phase", Value: "write-paths"}})
	require.NoError(t, err)
	_, err = quorum.UpdateOne(ctx,
		bson.D{{Key: "phase", Value: "write-paths"}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "updated", Value: true}}}},
	)
	require.NoError(t, err)
	err = quorum.FindOneAndUpdate(ctx,
		bson.D{{Key: "phase", Value: "write-paths"}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "findAndModify", Value: true}}}},
	).Err()
	require.NoError(t, err)
	_, err = quorum.DeleteOne(ctx, bson.D{{Key: "phase", Value: "write-paths"}})
	require.NoError(t, err)

	stopReplica(t, ctx, project, root, "replica-b")
	waitFor(t, ctx, primary, `
		SELECT count(*) = 0 FROM pg_stat_replication
		WHERE application_name IN ('replica_a', 'replica_b') AND state = 'streaming'
	`)
	t.Logf("default collection acknowledged with both replicas stopped: %s",
		insert(t, ctx, defaultCollection, "both-replicas-stopped-default"))
	t.Logf("local collection acknowledged with both replicas stopped: %s",
		insert(t, ctx, local, "both-replicas-stopped"))
	require.NoError(t, insertWithWriteConcern(ctx, db, "quorum_renamed",
		bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "phase", Value: "majority-overridden-by-w-one"}},
		bson.D{{Key: "w", Value: int32(1)}},
	))

	doc := bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "phase", Value: "write-concern-majority"}}
	result := make(chan error, 1)
	go func() {
		result <- insertWithWriteConcern(ctx, db, "default_writes", doc, bson.D{{Key: "w", Value: "majority"}})
	}()
	waitFor(t, ctx, primary, `
		SELECT EXISTS (
			SELECT FROM pg_stat_activity WHERE application_name = 'FerretDB' AND wait_event = 'SyncRep'
		)
	`)
	select {
	case err := <-result:
		t.Fatalf("majority writeConcern returned while both replicas were stopped: %v", err)
	default:
		t.Log("PostgreSQL reports the pending majority writeConcern is waiting on synchronous replication")
	}

	startReplica(t, ctx, project, root, "replica-b")
	waitFor(t, ctx, primary, `
		SELECT count(*) = 1 FROM pg_stat_replication
		WHERE application_name = 'replica_b' AND state = 'streaming' AND sync_state = 'quorum'
	`)
	select {
	case err := <-result:
		require.NoError(t, err)
		t.Log("pending majority writeConcern acknowledged after replica B restarted and rejoined")
	case <-ctx.Done():
		t.Fatal("majority writeConcern did not complete after replica B restarted")
	}

	require.NoError(t, db.RunCommand(ctx, bson.D{{Key: "drop", Value: "quorum_renamed"}}).Err())
	var policyCount int
	err = primary.QueryRow(ctx, `
		SELECT count(*) FROM public.parrotdb_collection_durability
		WHERE database_name = 'parrotdb_lab' AND collection_name = 'quorum_writes'
	`).Scan(&policyCount)
	require.NoError(t, err)
	require.Zero(t, policyCount)

	dropDB := client.Database("parrotdb_policy_cleanup")
	require.NoError(t, dropDB.RunCommand(ctx, bson.D{
		{Key: "create", Value: "collection"},
		{Key: "durability", Value: "quorum"},
	}).Err())
	require.NoError(t, dropDB.RunCommand(ctx, bson.D{{Key: "dropDatabase", Value: 1}}).Err())
	err = primary.QueryRow(ctx, `
		SELECT count(*) FROM public.parrotdb_collection_durability
		WHERE database_name = 'parrotdb_policy_cleanup'
	`).Scan(&policyCount)
	require.NoError(t, err)
	require.Zero(t, policyCount)
}

func BenchmarkWritePolicies(b *testing.B) {
	primaryURL := os.Getenv("PARROTDB_LAB_PRIMARY")
	if primaryURL == "" {
		b.Skip("run bash lab/replication/run.sh to start the disposable cluster")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	client := mongoClient(b, primaryURL)
	db := client.Database("parrotdb_bench")
	policies := []struct {
		name       string
		durability string
	}{
		{name: "local", durability: "local"},
		{name: "quorum", durability: "quorum"},
	}
	for _, policy := range policies {
		require.NoError(b, db.RunCommand(ctx, bson.D{
			{Key: "create", Value: policy.name},
			{Key: "durability", Value: policy.durability},
		}).Err())
	}

	for _, policy := range policies {
		b.Run(policy.name, func(b *testing.B) {
			coll := db.Collection(policy.name)
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					id := bson.NewObjectID()
					_, err := coll.InsertOne(ctx, bson.D{
						{Key: "_id", Value: id},
						{Key: "payload", Value: "benchmark"},
					})
					if err != nil {
						b.Errorf("insert _id %s: %v", id, err)
						return
					}
				}
			})
		})
	}
}

func connect(t testing.TB, ctx context.Context, dsn string) *pgx.Conn {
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

func mongoClient(t testing.TB, primaryURL string) *mongo.Client {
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
	return client
}

func insertWithWriteConcern(ctx context.Context, db *mongo.Database, collection string, document bson.D, writeConcern bson.D) error {
	return db.RunCommand(ctx, bson.D{
		{Key: "insert", Value: collection},
		{Key: "documents", Value: bson.A{document}},
		{Key: "writeConcern", Value: writeConcern},
	}).Err()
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
