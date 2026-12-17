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
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/FerretDB/wire/wirebson"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/FerretDB/FerretDB/v2/ferretdb"
	"github.com/FerretDB/FerretDB/v2/internal/handler/middleware"
	"github.com/FerretDB/FerretDB/v2/internal/util/setup"
	"github.com/FerretDB/FerretDB/v2/internal/util/state"
	"github.com/FerretDB/FerretDB/v2/internal/util/testutil"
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
	requireTLS(t, ctx, primary)
	testEmbeddedSecureTransport(t, ctx, primary, primaryURL)
	waitFor(t, ctx, primary, `
		SELECT count(*) = 2 FROM pg_stat_replication
		WHERE application_name IN ('replica_a', 'replica_b') AND state = 'streaming' AND sync_state = 'quorum'
	`)

	client := mongoClient(t, primaryURL)
	db := client.Database("parrotdb_lab")

	testUserManagement(t, ctx, primary, primaryURL)

	err := db.RunCommand(ctx, rawBSON(t, wirebson.MustDocument(
		"create", "invalid_policy",
		"durability", "best-effort",
	))).Err()
	require.Error(t, err)
	collections, err := db.ListCollectionNames(ctx, rawBSON(t, wirebson.MustDocument("name", "invalid_policy")))
	require.NoError(t, err)
	require.Empty(t, collections)
	require.NoError(t, db.CreateCollection(ctx, "default_writes"))
	insert(t, ctx, db.Collection("default_writes"), "before-policy-table")

	policies := map[string]string{
		"local_writes":  "local",
		"quorum_writes": "quorum",
	}
	for name, policy := range policies {
		require.NoError(t, db.RunCommand(ctx, rawBSON(t, wirebson.MustDocument(
			"create", name,
			"durability", policy,
		))).Err())
	}

	testDurabilityDDLAtomicity(t, ctx, client, primary)

	var storedPolicy string
	require.NoError(t, primary.QueryRow(ctx, `
		SELECT durability FROM public.parrotdb_collection_durability
		WHERE database_name = 'parrotdb_lab' AND collection_name = 'quorum_writes'
	`).Scan(&storedPolicy))
	require.Equal(t, "quorum", storedPolicy)

	admin := client.Database("admin")
	require.NoError(t, admin.RunCommand(ctx, rawBSON(t, wirebson.MustDocument(
		"renameCollection", "parrotdb_lab.quorum_writes",
		"to", "parrotdb_lab.quorum_renamed",
	))).Err())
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

	_, err = quorum.InsertOne(ctx, rawBSON(t, wirebson.MustDocument("phase", "write-paths")))
	require.NoError(t, err)
	_, err = quorum.UpdateOne(ctx,
		rawBSON(t, wirebson.MustDocument("phase", "write-paths")),
		rawBSON(t, wirebson.MustDocument("$set", wirebson.MustDocument("updated", true))),
	)
	require.NoError(t, err)
	err = quorum.FindOneAndUpdate(ctx,
		rawBSON(t, wirebson.MustDocument("phase", "write-paths")),
		rawBSON(t, wirebson.MustDocument("$set", wirebson.MustDocument("findAndModify", true))),
	).Err()
	require.NoError(t, err)
	_, err = quorum.DeleteOne(ctx, rawBSON(t, wirebson.MustDocument("phase", "write-paths")))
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
		wirebson.MustDocument("_id", wirebson.ObjectID(bson.NewObjectID()), "phase", "majority-overridden-by-w-one"),
		wirebson.MustDocument("w", int32(1)),
	))

	doc := wirebson.MustDocument("_id", wirebson.ObjectID(bson.NewObjectID()), "phase", "write-concern-majority")
	result := make(chan error, 1)

	go func() {
		result <- insertWithWriteConcern(ctx, db, "default_writes", doc, wirebson.MustDocument("w", "majority"))
	}()
	waitFor(t, ctx, primary, `
		SELECT EXISTS (
			SELECT FROM pg_stat_activity WHERE application_name = 'FerretDB' AND wait_event = 'SyncRep'
		)
	`)
	select {
	case writeErr := <-result:
		t.Fatalf("majority writeConcern returned while both replicas were stopped: %v", writeErr)
	default:
		t.Log("PostgreSQL reports the pending majority writeConcern is waiting on synchronous replication")
	}

	startReplica(t, ctx, project, root, "replica-b")
	waitFor(t, ctx, primary, `
		SELECT count(*) = 1 FROM pg_stat_replication
		WHERE application_name = 'replica_b' AND state = 'streaming' AND sync_state = 'quorum'
	`)
	select {
	case writeErr := <-result:
		require.NoError(t, writeErr)
		t.Log("pending majority writeConcern acknowledged after replica B restarted and rejoined")
	case <-ctx.Done():
		t.Fatal("majority writeConcern did not complete after replica B restarted")
	}

	require.NoError(t, db.RunCommand(ctx, rawBSON(t, wirebson.MustDocument("drop", "quorum_renamed"))).Err())
	var policyCount int
	err = primary.QueryRow(ctx, `
		SELECT count(*) FROM public.parrotdb_collection_durability
		WHERE database_name = 'parrotdb_lab' AND collection_name = 'quorum_writes'
	`).Scan(&policyCount)
	require.NoError(t, err)
	require.Zero(t, policyCount)

	dropDB := client.Database("parrotdb_policy_cleanup")
	require.NoError(t, dropDB.RunCommand(ctx, rawBSON(t, wirebson.MustDocument(
		"create", "collection",
		"durability", "quorum",
	))).Err())
	require.NoError(t, dropDB.RunCommand(ctx, rawBSON(t, wirebson.MustDocument("dropDatabase", int32(1)))).Err())
	err = primary.QueryRow(ctx, `
		SELECT count(*) FROM public.parrotdb_collection_durability
		WHERE database_name = 'parrotdb_policy_cleanup'
	`).Scan(&policyCount)
	require.NoError(t, err)
	require.Zero(t, policyCount)

	testPointInTimeRecovery(t, ctx, primary, db, primaryURL, project, root)
}

func testDurabilityDDLAtomicity(t *testing.T, ctx context.Context, client *mongo.Client, pg *pgx.Conn) {
	t.Helper()

	db := client.Database("parrotdb_ddl_atomic")
	create := func(name, policy string) error {
		return db.RunCommand(ctx, rawBSON(t, wirebson.MustDocument("create", name, "durability", policy))).Err()
	}

	require.NoError(t, create("original", "quorum"))
	insert(t, ctx, db.Collection("original"), "must-survive")

	_, err := pg.Exec(ctx, `
		CREATE FUNCTION public.reject_durability_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION 'blocked durability mutation';
		END;
		$$;
		CREATE TRIGGER reject_durability_mutation BEFORE INSERT OR UPDATE OR DELETE
		ON public.parrotdb_collection_durability FOR EACH ROW EXECUTE FUNCTION public.reject_durability_mutation();
	`)
	require.NoError(t, err)

	require.ErrorContains(t, create("failed_create", "local"), "blocked durability mutation")
	names, err := db.ListCollectionNames(ctx, rawBSON(t, wirebson.MustDocument()))
	require.NoError(t, err)
	require.Equal(t, []string{"original"}, names)
	commands := []*wirebson.Document{
		wirebson.MustDocument("renameCollection", "parrotdb_ddl_atomic.original", "to", "parrotdb_ddl_atomic.failed_rename"),
		wirebson.MustDocument("drop", "original"),
		wirebson.MustDocument("dropDatabase", int32(1)),
	}

	for _, command := range commands {
		adminDB := db
		if command.Command() == "renameCollection" {
			adminDB = client.Database("admin")
		}

		require.ErrorContains(t, adminDB.RunCommand(ctx, rawBSON(t, command)).Err(), "blocked durability mutation")
		remaining, listErr := db.ListCollectionNames(ctx, rawBSON(t, wirebson.MustDocument()))
		require.NoError(t, listErr)
		require.Equal(t, []string{"original"}, remaining)
	}

	require.NoError(t, db.Collection("original").FindOne(ctx, rawBSON(t, wirebson.MustDocument("phase", "must-survive"))).Err())
	_, err = pg.Exec(ctx, `
		DROP TRIGGER reject_durability_mutation ON public.parrotdb_collection_durability;
		DROP FUNCTION public.reject_durability_mutation();
	`)
	require.NoError(t, err)
	require.NoError(t, create("original", "quorum"))
	var commandErr mongo.CommandError
	require.ErrorAs(t, create("original", "local"), &commandErr)
	require.Equal(t, "NamespaceExists", commandErr.Name)
	require.NoError(t, db.Drop(ctx))
}

func testEmbeddedSecureTransport(t *testing.T, ctx context.Context, primary *pgx.Conn, primaryURL string) {
	t.Helper()

	const appDB = "parrotdb_restricted"

	certDir := os.Getenv("PARROTDB_LAB_CERT_DIR")
	require.NotEmpty(t, certDir)
	caCert, err := os.ReadFile(filepath.Join(certDir, "ca.crt"))
	require.NoError(t, err)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(caCert))

	pgURL, err := url.Parse(primaryURL)
	require.NoError(t, err)
	query := pgURL.Query()
	query.Set("synchronous_commit", "local")
	query.Set("pool_min_conns", "0")
	query.Set("pool_max_conns", "1")
	pgURL.RawQuery = query.Encode()

	telemetry := false
	server, err := ferretdb.New(&ferretdb.Config{
		PostgreSQLURL:          pgURL.String(),
		Auth:                   true,
		TLSAddr:                "127.0.0.1:0",
		TLSCertFile:            filepath.Join(certDir, "server.crt"),
		TLSKeyFile:             filepath.Join(certDir, "server.key"),
		RequireSecureTransport: true,
		ApplicationDatabase:    appDB,
		StateDir:               t.TempDir(),
		Telemetry:              &telemetry,
	})
	require.NoError(t, err)

	runCtx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)
		server.Run(runCtx)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})

	uri := server.MongoDBURI()
	require.Contains(t, uri, "tls=true")
	clientOptions := func() *options.ClientOptions {
		return options.Client().ApplyURI(uri).
			SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}).
			SetRetryWrites(false)
	}

	list := rawBSON(t, wirebson.MustDocument("listDatabases", int32(1), "nameOnly", true))
	anonymous := connectMongo(t, clientOptions())
	err = anonymous.Database("admin").RunCommand(ctx, list).Err()

	var commandErr mongo.CommandError
	require.ErrorAs(t, err, &commandErr)
	require.Equal(t, "Unauthorized", commandErr.Name)

	password, ok := pgURL.User.Password()
	require.True(t, ok)

	client := connectMongo(t, clientOptions().SetAuth(options.Credential{
		AuthMechanism: "SCRAM-SHA-256",
		AuthSource:    "admin",
		Username:      pgURL.User.Username(),
		Password:      password,
	}))
	require.NoError(t, client.Database("admin").RunCommand(ctx, list).Err())
	testApplicationAuthorization(t, ctx, primary, client, clientOptions, appDB, list)
}

func testApplicationAuthorization(
	t *testing.T, ctx context.Context, primary *pgx.Conn, admin *mongo.Client,
	clientOptions func() *options.ClientOptions, appDB string, list bson.Raw,
) {
	t.Helper()

	_, err := primary.Exec(ctx, "CREATE ROLE parrotdb_app_read; CREATE ROLE parrotdb_app_write")
	require.NoError(t, err)

	newUser := func(name string) *mongo.Client {
		password := rand.Text()
		create := rawBSON(t, wirebson.MustDocument("createUser", name, "pwd", password, "roles", wirebson.MustArray()))
		require.NoError(t, admin.Database("admin").RunCommand(ctx, create).Err())

		return connectMongo(t, clientOptions().SetAuth(options.Credential{
			AuthMechanism: "SCRAM-SHA-256",
			AuthSource:    "admin",
			Username:      name,
			Password:      password,
		}))
	}

	reader := newUser("lab_scoped_reader")
	writer := newUser("lab_scoped_writer")
	ungranted := newUser("lab_ungranted")

	_, err = primary.Exec(ctx, `
		GRANT parrotdb_app_read TO lab_scoped_reader;
		GRANT parrotdb_app_write TO lab_scoped_writer;
	`)
	require.NoError(t, err)

	requireUnauthorized := func(err error) {
		var commandErr mongo.CommandError
		require.ErrorAs(t, err, &commandErr)
		require.Equal(t, "Unauthorized", commandErr.Name)
	}

	const collection = "data"
	const otherDB = "parrotdb_private"

	insert(t, ctx, admin.Database(otherDB).Collection(collection), "private")
	insert(t, ctx, writer.Database(appDB).Collection(collection), "public")
	insert(t, ctx, writer.Database(appDB).Collection(collection), "public")

	public := rawBSON(t, wirebson.MustDocument("phase", "public"))
	private := rawBSON(t, wirebson.MustDocument("phase", "private"))

	for _, app := range []*mongo.Client{reader, writer} {
		require.NoError(t, app.Database(appDB).Collection(collection).FindOne(ctx, public).Err())
		requireUnauthorized(app.Database(otherDB).Collection(collection).FindOne(ctx, private).Err())
		requireUnauthorized(app.Database("admin").RunCommand(ctx, list).Err())
	}

	cursor, err := reader.Database(appDB).Collection(collection).Find(ctx, public, options.Find().SetBatchSize(1))
	require.NoError(t, err)

	var documents []bson.Raw
	require.NoError(t, cursor.All(ctx, &documents))
	require.Len(t, documents, 2)

	_, err = reader.Database(appDB).Collection(collection).InsertOne(ctx, public)
	requireUnauthorized(err)
	_, err = writer.Database(otherDB).Collection(collection).InsertOne(ctx, public)
	requireUnauthorized(err)
	requireUnauthorized(ungranted.Database(appDB).Collection(collection).FindOne(ctx, public).Err())

	aggregate := rawBSON(t, wirebson.MustDocument(
		"aggregate", collection, "pipeline", wirebson.MustArray(), "cursor", wirebson.MustDocument(),
	))
	requireUnauthorized(writer.Database(appDB).RunCommand(ctx, aggregate).Err())

	_, err = primary.Exec(ctx, "REVOKE parrotdb_app_read FROM lab_scoped_reader")
	require.NoError(t, err)
	requireUnauthorized(reader.Database(appDB).Collection(collection).FindOne(ctx, public).Err())
	t.Log("application authorization enforced access, write permissions, and live role revocation")
}

func testUserManagement(t *testing.T, ctx context.Context, primary *pgx.Conn, primaryURL string) {
	t.Helper()

	const username = "lab_application"

	provider, err := state.NewProvider("")
	require.NoError(t, err)
	server := setup.Setup(ctx, &setup.SetupOpts{
		Logger:        testutil.LevelLogger(t, slog.LevelWarn),
		StateProvider: provider,
		Metrics:       middleware.NewMetrics(),
		PostgreSQLURL: primaryURL,
		Auth:          true,
		TCPAddr:       "127.0.0.1:0",
		Mode:          middleware.NormalMode,
	})
	require.NotNil(t, server)
	runCtx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)
		server.Run(runCtx)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})

	backend, err := url.Parse(primaryURL)
	require.NoError(t, err)
	address := "mongodb://" + server.WireListener.TCPAddr().String()
	adminURI := url.URL{Scheme: "mongodb", Host: server.WireListener.TCPAddr().String(), User: backend.User}
	admin := connectMongo(t, options.Client().ApplyURI(adminURI.String()))
	password := rand.Text()
	adminDB := admin.Database("admin")
	require.NoError(t, adminDB.RunCommand(ctx, rawBSON(t, wirebson.MustDocument(
		"createUser", username,
		"pwd", password,
		"roles", wirebson.MustArray(wirebson.MustDocument("role", "readAnyDatabase", "db", "admin")),
	))).Err())

	require.NoError(t, adminDB.RunCommand(ctx, rawBSON(t, wirebson.MustDocument(
		"createUser", "lab_empty_roles", "pwd", password, "roles", wirebson.MustArray(),
	))).Err())
	require.NoError(t, adminDB.RunCommand(ctx, rawBSON(t, wirebson.MustDocument(
		"createUser", "lab_omitted_roles", "pwd", password,
	))).Err())

	for _, name := range []string{username, "lab_empty_roles", "lab_omitted_roles"} {
		var superuser bool

		require.NoError(t, primary.QueryRow(ctx, "SELECT rolsuper FROM pg_roles WHERE rolname::text = $1", name).Scan(&superuser))
		require.False(t, superuser, "%s must not receive PostgreSQL SUPERUSER", name)
	}

	var invalidRoles mongo.CommandError

	err = adminDB.RunCommand(ctx, rawBSON(t, wirebson.MustDocument(
		"createUser", "lab_invalid_roles", "pwd", password, "roles", "not-an-array",
	))).Err()
	require.ErrorAs(t, err, &invalidRoles)
	require.Equal(t, "TypeMismatch", invalidRoles.Name)

	const phase = "authenticated-application-read"

	insert(t, ctx, admin.Database("parrotdb_auth_lab").Collection("data"), phase)
	app := connectMongo(t, options.Client().ApplyURI(address).SetAuth(options.Credential{
		AuthMechanism: "SCRAM-SHA-256",
		AuthSource:    "admin",
		Username:      username,
		Password:      password,
	}))
	require.NoError(t, app.Database("parrotdb_auth_lab").Collection("data").
		FindOne(ctx, rawBSON(t, wirebson.MustDocument("phase", phase))).Err())

	for _, cmd := range []*wirebson.Document{
		wirebson.MustDocument("createUser", "unexpected_user", "pwd", password, "roles", wirebson.MustArray()),
		wirebson.MustDocument("updateUser", username, "pwd", password),
		wirebson.MustDocument("dropUser", username),
		wirebson.MustDocument("dropAllUsersFromDatabase", int32(1)),
		wirebson.MustDocument("usersInfo", username, "showCredentials", true),
	} {
		var commandErr mongo.CommandError

		cmdErr := app.Database("admin").RunCommand(ctx, rawBSON(t, cmd)).Err()
		require.ErrorAs(t, cmdErr, &commandErr, "%s", cmd.Command())
		require.Equal(t, "Unauthorized", commandErr.Name, "%s", cmd.Command())
	}

	t.Log("user management is allowed for the administrator and denied for the authenticated application user")
}

func testPointInTimeRecovery(
	t *testing.T,
	ctx context.Context,
	primary *pgx.Conn,
	db *mongo.Database,
	primaryURL, project, root string,
) {
	t.Helper()

	createRecoveryArchive(t, ctx, primary, db.Collection("default_writes"), project, root)
	recoveryStarted := time.Now()

	require.NoError(t, primary.Close(ctx))
	compose(t, ctx, project, root, "stop", "primary", "replica-a", "replica-b")
	compose(t, ctx, project, root, "up", "--wait", "restored")

	addr, err := exec.CommandContext(ctx, "docker", "compose", "--project-name", project,
		"--file", filepath.Join(root, "lab", "replication", "compose.yml"), "port", "restored", "5432",
	).Output()
	require.NoError(t, err)
	restoredURL, err := url.Parse(primaryURL)
	require.NoError(t, err)
	restoredURL.Host = string(bytes.TrimSpace(addr))

	restoredPG := connect(t, ctx, restoredURL.String())
	verifyRecoveredDatabase(t, ctx, restoredPG, restoredURL.String())
	t.Logf(
		"local recovery completed in %s (restore preparation through verified reads); "+
			"replayed the post-backup write and excluded the later deletion and insert", time.Since(recoveryStarted),
	)

	require.NoError(t, restoredPG.Close(ctx))
	compose(t, ctx, project, root, "stop", "restored")
	compose(t, ctx, project, root, "rm", "--force", "restored")
	compose(t, ctx, project, root, "up", "--wait", "primary", "replica-a", "replica-b")
}

func TestRecoveryArchiveHandoff(t *testing.T) {
	stage := os.Getenv("PARROTDB_LAB_RECOVERY_STAGE")
	if stage == "" {
		t.Skip("run the replication lab's export or restore mode")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()

	dsn := os.Getenv("PARROTDB_LAB_PRIMARY")
	pg := connect(t, ctx, dsn)
	requireTLS(t, ctx, pg)

	switch stage {
	case "export":
		project := os.Getenv("PARROTDB_LAB_PROJECT")
		root := os.Getenv("PARROTDB_LAB_ROOT")

		require.NotEmpty(t, project)
		require.NotEmpty(t, root)

		db := mongoClient(t, dsn).Database("parrotdb_lab")
		collection := db.Collection("default_writes")
		insert(t, ctx, collection, "before-policy-table")
		create := rawBSON(t, wirebson.MustDocument("create", "local_writes", "durability", "local"))
		require.NoError(t, db.RunCommand(ctx, create).Err())
		createRecoveryArchive(t, ctx, pg, collection, project, root)
	case "restore":
		verifyRecoveredDatabase(t, ctx, pg, dsn)
		t.Log("fresh backend replayed the post-backup write and excluded the later deletion and insert")
	default:
		t.Fatalf("unknown recovery stage %q", stage)
	}
}

// createRecoveryArchive creates a verified encrypted base backup and archives a WAL recovery target.
func createRecoveryArchive(
	t *testing.T, ctx context.Context, primary *pgx.Conn, collection *mongo.Collection, project, root string,
) {
	t.Helper()

	compose(t, ctx, project, root, "exec", "-T", "primary", "bash", "-ec", `
		gosu postgres test -r /tmp/parrotdb-tls/backup.crt || {
			echo "PostgreSQL cannot read the public backup recipient certificate" >&2
			exit 1
		}
		scratch=$(mktemp -d)
		trap 'rm -rf "$scratch"' EXIT
		PGPASSWORD="$POSTGRES_PASSWORD" pg_basebackup -h 127.0.0.1 -U lab -D "$scratch" -X stream -c fast
		pg_verifybackup "$scratch"
		bash /lab/archive.sh backup "$scratch"
		test ! -e /backup-secret/backup.key
		if openssl cms -decrypt -binary -inform DER -in /archive/basebackup.der -inkey /tls-input/server.key -out /dev/null; then
			echo "backup unexpectedly decrypted with the primary's TLS key" >&2
			exit 1
		fi
	`,
	)

	insert(t, ctx, collection, "after-base-backup")

	var restoreSegment string
	require.NoError(t, primary.QueryRow(ctx, `
		SELECT pg_walfile_name(pg_create_restore_point('parrotdb_before_delete'))
	`).Scan(&restoreSegment))

	deleted, err := collection.DeleteOne(ctx, rawBSON(t, wirebson.MustDocument("phase", "after-base-backup")))
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted.DeletedCount)
	insert(t, ctx, collection, "after-restore-point")

	_, err = primary.Exec(ctx, "SELECT pg_switch_wal()")
	require.NoError(t, err)
	t.Logf("waiting for encrypted restore-point WAL segment %s", restoreSegment)
	waitFor(t, ctx, primary, "SELECT (pg_stat_file('/archive/wal/' || $1 || '.der', true)).size > 0 IS TRUE", restoreSegment)
}

// verifyRecoveredDatabase checks durability metadata and reads on the replayed timeline.
func verifyRecoveredDatabase(t *testing.T, ctx context.Context, restoredPG *pgx.Conn, restoredURL string) {
	t.Helper()

	requireTLS(t, ctx, restoredPG)
	waitFor(t, ctx, restoredPG, "SELECT NOT pg_is_in_recovery()")

	var durability string
	require.NoError(t, restoredPG.QueryRow(
		ctx, `
		SELECT durability FROM public.parrotdb_collection_durability
		WHERE database_name = 'parrotdb_lab' AND collection_name = 'local_writes'
		`,
	).Scan(&durability))
	require.Equal(t, "local", durability)

	restoredClient := mongoClient(t, restoredURL)
	restored := restoredClient.Database("parrotdb_lab").Collection("default_writes")

	for _, phase := range []string{"before-policy-table", "after-base-backup"} {
		require.NoError(t, restored.FindOne(ctx, rawBSON(t, wirebson.MustDocument("phase", phase))).Err(), "%s", phase)
	}

	filter := rawBSON(t, wirebson.MustDocument("phase", "after-restore-point"))
	require.ErrorIs(t, restored.FindOne(ctx, filter).Err(), mongo.ErrNoDocuments)
}

func BenchmarkWritePolicies(b *testing.B) {
	primaryURL := os.Getenv("PARROTDB_LAB_PRIMARY")
	if primaryURL == "" {
		b.Skip("run bash lab/replication/run.sh to start the disposable cluster")
	}

	ctx, cancel := context.WithTimeout(b.Context(), 10*time.Minute)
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
		require.NoError(b, db.RunCommand(ctx, rawBSON(b, wirebson.MustDocument(
			"create", policy.name,
			"durability", policy.durability,
		))).Err())
	}

	for _, policy := range policies {
		b.Run(policy.name, func(b *testing.B) {
			coll := db.Collection(policy.name)

			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					id := bson.NewObjectID()
					doc := wirebson.MustDocument(
						"_id", wirebson.ObjectID(id),
						"payload", "benchmark",
					)

					raw, err := doc.Encode()
					if err != nil {
						b.Error(err)
						return
					}

					if _, insertErr := coll.InsertOne(ctx, bson.Raw(raw)); insertErr != nil {
						b.Errorf("insert _id %s: %v", id, insertErr)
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
		cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer cancelCleanup()
		require.NoError(t, conn.Close(cleanupCtx))
	})

	return conn
}

func requireTLS(t testing.TB, ctx context.Context, conn *pgx.Conn) {
	t.Helper()

	var tlsEnabled bool
	require.NoError(t, conn.QueryRow(ctx, "SELECT ssl FROM pg_stat_ssl WHERE pid = pg_backend_pid()").Scan(&tlsEnabled))
	require.True(t, tlsEnabled, "PostgreSQL connection must use TLS")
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

	return connectMongo(t, options.Client().ApplyURI(f.MongoDBURI()).SetRetryWrites(false))
}

func connectMongo(t testing.TB, opts *options.ClientOptions) *mongo.Client {
	t.Helper()
	client, err := mongo.Connect(opts)
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer cancelCleanup()
		require.NoError(t, client.Disconnect(cleanupCtx))
	})

	return client
}

func insertWithWriteConcern(
	ctx context.Context,
	db *mongo.Database,
	collection string,
	document, writeConcern *wirebson.Document,
) error {
	cmd, err := wirebson.MustDocument(
		"insert", collection,
		"documents", wirebson.MustArray(document),
		"writeConcern", writeConcern,
	).Encode()
	if err != nil {
		return err
	}

	return db.RunCommand(ctx, bson.Raw(cmd)).Err()
}

func insert(t *testing.T, ctx context.Context, coll *mongo.Collection, phase string) time.Duration {
	t.Helper()

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	_, err := coll.InsertOne(ctx, rawBSON(t, wirebson.MustDocument(
		"_id", wirebson.ObjectID(bson.NewObjectID()),
		"phase", phase,
	)))
	require.NoError(t, err, "%s", phase)

	return time.Since(start)
}

func rawBSON(t testing.TB, doc *wirebson.Document) bson.Raw {
	t.Helper()
	raw, err := doc.Encode()
	require.NoError(t, err)

	return bson.Raw(raw)
}

func stopReplica(t *testing.T, ctx context.Context, project, root, service string) {
	t.Helper()
	compose(t, ctx, project, root, "stop", service)
	t.Cleanup(func() {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer cancelCleanup()
		compose(t, cleanupCtx, project, root, "start", service)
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

func waitFor(t *testing.T, ctx context.Context, conn *pgx.Conn, query string, args ...any) {
	t.Helper()

	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		var ok bool
		require.NoError(t, conn.QueryRow(ctx, query, args...).Scan(&ok))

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
