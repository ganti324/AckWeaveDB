// SPDX-License-Identifier: Apache-2.0

package failover_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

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
	require.NoError(t, db.RunCommand(ctx, bson.D{
		{Key: "create", Value: "acknowledged"},
		{Key: "durability", Value: "quorum"},
	}).Err())

	initialLeader := waitForLeader(t, ctx, restURLs, "")
	waitForSyncStandby(t, ctx, restURLs)
	docID := bson.NewObjectID()
	require.NoError(t, insertWithMajority(ctx, db, "acknowledged", docID, "before-failover"))

	killService(t, ctx, project, root, initialLeader)
	newLeader := waitForLeader(t, ctx, restURLs, initialLeader)
	t.Logf("Patroni promoted %s after primary %s was killed", newLeader, initialLeader)

	coll := db.Collection("acknowledged")
	waitForRead(t, ctx, coll, docID)
	require.NoError(t, insertWithMajority(ctx, db, "acknowledged", bson.NewObjectID(), "after-promotion"))

	startService(t, ctx, project, root, initialLeader)
	require.Equal(t, newLeader, waitForLeader(t, ctx, restURLs, ""))
	waitForStreamingStandby(t, ctx, primaryURL, patroniMemberName(initialLeader))

	t.Log("the former primary rejoined as a standby; only one Patroni member reports the primary role")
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

func insertWithMajority(ctx context.Context, db *mongo.Database, collection string, id bson.ObjectID, phase string) error {
	return db.RunCommand(ctx, bson.D{
		{Key: "insert", Value: collection},
		{Key: "documents", Value: bson.A{bson.D{{Key: "_id", Value: id}, {Key: "phase", Value: phase}}}},
		{Key: "writeConcern", Value: bson.D{{Key: "w", Value: "majority"}}},
	}).Err()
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
		err := coll.FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Err()
		if err == nil {
			return
		}
		if errors.Is(err, mongo.ErrNoDocuments) {
			t.Fatalf("majority-acknowledged document %s was lost after promotion", id)
		}

		select {
		case <-ctx.Done():
			t.Fatalf("ParrotDB did not recover its PostgreSQL connection: %v (last error: %v)", ctx.Err(), err)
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
			_ = conn.Close(context.Background())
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

func runCompose(t *testing.T, ctx context.Context, project, root string, args ...string) {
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
}
