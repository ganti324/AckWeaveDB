# AckWeaveDB replication lab

Run from the repository root with Go 1.26.12+, Docker Compose v2 and `openssl`:

```sh
bash lab/replication/run.sh
```

The script generates a disposable TLS CA and PostgreSQL server certificate, then starts a PostgreSQL 17 +
DocumentDB primary and two physical streaming standbys.
AckWeaveDB connections to PostgreSQL require `sslmode=verify-full` against that CA.
The test starts the embedded API with its secure-transport guard and checks that its verified TLS MongoDB listener
rejects an anonymous data request and accepts the same request after SCRAM authentication.
The lab uses random loopback ports and throwaway credentials, and removes its containers and volumes on exit.
The Go test starts one embedded AckWeaveDB server and uses a MongoDB driver to create collections with
different durability policies:

| Collection policy      | PostgreSQL setting                | Acknowledgment rule                                                                           |
| ---------------------- | --------------------------------- | --------------------------------------------------------------------------------------------- |
| `durability: "local"`  | `synchronous_commit=local`        | The primary flushes its WAL; it does not wait for a standby.                                  |
| `durability: "quorum"` | `synchronous_commit=remote_apply` | The primary waits for PostgreSQL's configured synchronous standby policy to apply the commit. |

For example, `db.RunCommand(ctx, bson.D{{"create", "orders"}, {"durability", "quorum"}})` creates a
collection with remote-apply acknowledgments.
The first such collection creates `public.parrotdb_collection_durability` in PostgreSQL;
the configured PostgreSQL role needs permission to create a table in `public`.
Other AckWeaveDB instances sharing the PostgreSQL database need permission to read and update this table.
The metadata follows collection rename and is removed on
collection or database drop in the same PostgreSQL transaction as the namespace change.
The lab forces policy writes to fail and checks that the namespace changes roll back too.
Policies are set at collection creation; retrying with a different policy is rejected.
Pause application writes to affected namespaces before administrative renames and drops because an
in-flight write may already have looked up its policy.

The collection policy is applied to MongoDB insert, update, delete, and find-and-modify commands.
These commands also honor `writeConcern.w` values `1` and `"majority"`: explicit `w: 1` overrides a
quorum collection policy, while `"majority"` overrides the default policy and waits for a configured
synchronous standby to apply the commit.
Unsupported options such as `j`, `wtimeoutMS`, and unacknowledged `w: 0` are rejected.

The test reuses one PostgreSQL connection to check that session settings are reset, rejects unknown
policies, and verifies that metadata follows collection rename and is removed on drop.
It stops one standby and verifies a quorum write can proceed through the other.
With both standbys stopped, local and `w: 1` writes succeed while an explicit majority write reaches
PostgreSQL's `SyncRep` wait.
Restarting one standby lets that pending write complete.

The script also runs `BenchmarkWritePolicies`, a concurrent insert benchmark that reports Go benchmark
throughput, latency, and allocations for local and quorum policies while both standbys are healthy.
Results are machine- and configuration-specific; this is a reproducible lab benchmark, not a
production performance claim.

The replication test also exercises point-in-time recovery (PITR) from encrypted backups.
It takes a physical backup with `pg_basebackup`, verifies it with `pg_verifybackup`, and encrypts the backup
and PostgreSQL write-ahead log (WAL) segments using OpenSSL CMS with AES-256-GCM.
The primary gets only the public backup recipient certificate; the restore service gets the corresponding private key.
The drill checks that the primary's TLS key cannot decrypt the backup.
After the backup, it inserts a document, creates a named restore point, then deletes that document
and inserts another one.
With the original cluster stopped, a fresh PostgreSQL data volume is populated from the encrypted repository
and WAL is replayed to the named point.
It verifies that the document written after the backup is recovered, the later insert is absent,
and the collection durability metadata is preserved.
The test reports elapsed time from restore preparation through verified reads; it excludes backup creation and WAL archival.
It then restarts the original lab cluster so the benchmark can run.
In the local drill, the encrypted repository and restore key are on the same Docker host and are deleted when the lab exits.

The [off-host recovery workflow](https://github.com/ganti324/AckWeaveDB/actions/workflows/ackweavedb-recovery.yml)
repeats the drill across two ephemeral runners.
The restore runner generates the private key and shares only the public certificate.
The backup runner sends the encrypted base backup and WAL through a one-day Actions artifact.
The restore runner starts with fresh volumes and a new TLS certificate, rotates the restored lab password,
and verifies the named recovery point.
It reports restore time starting at archive import, excluding backup and artifact transfer.
Rerun all jobs together when retrying the workflow, since each attempt exchanges its own certificate and archive.

The lab scripts are not a production backup tool.
Actions artifacts are for synthetic lab data only and are not a production repository or retention control.
For a real deployment, measure recovery point and recovery time against explicit objectives using representative data,
independently protected encrypted off-host storage, separately managed keys, and alerts for stalled archiving.
See the PostgreSQL documentation for
[`pg_basebackup`](https://www.postgresql.org/docs/17/app-pgbasebackup.html) and
[`pg_verifybackup`](https://www.postgresql.org/docs/17/app-pgverifybackup.html),
and [continuous archiving and PITR](https://www.postgresql.org/docs/17/continuous-archiving.html).

The hosted lab also rehearses replacing and rolling back the AckWeaveDB binary from baseline `8c9be724` without
changing the PostgreSQL or DocumentDB versions.
To run it locally, set `PARROTDB_LAB_BASELINE` and `PARROTDB_LAB_CANDIDATE` to the
absolute paths of two standalone binaries built from the revisions being tested, then run the same lab script.
It writes using the baseline, reads that write and adds another using the candidate, then rolls back and verifies
both writes are readable and a new write succeeds.
All three stages check that the quorum collection policy survives.
This is a binary-only rehearsal, not proof that PostgreSQL or DocumentDB can be downgraded in place.

## Backend upgrade and rollback

Run the backend rehearsal separately:

```sh
bash lab/replication/run.sh --backend-upgrade
```

The rehearsal moves the same data volume from PostgreSQL 17.5 with DocumentDB 0.106 to
PostgreSQL 17.12 with DocumentDB 0.107.
It builds the target from a digest-pinned DocumentDB image and installs exact PostgreSQL package versions
from the image's signed APT repository.
The target applies Debian package updates without upgrading the DocumentDB dependencies from the PostgreSQL
APT repository.
It also rebuilds the container's `gosu` helper with a pinned Go toolchain.
The [Security workflow](../../.github/workflows/security.yml) checks the target image for fixable high and critical
package vulnerabilities.
The rehearsal updates `documentdb_core` and `documentdb` together and verifies the installed versions,
an existing document, enforcement of a unique index, the collection durability policy, and a new write.
To roll back, it starts the original image with a **fresh** volume populated from the pre-upgrade snapshot.
The restored backend accepts writes, but it does not contain writes acknowledged after the snapshot.
Do not point the old image at the upgraded volume.

This tests one backend combination; it does not qualify the image for production.
This lab uses a clean-shutdown snapshot of a disposable single primary on one Docker host.
It does not validate PostgreSQL major upgrades, rolling upgrades of a live cluster, or recovery of
post-upgrade writes.

## Durability trade-offs

The trade-off is availability versus the guarantee at acknowledgment time.
A local acknowledgment does not guarantee that the write survived on a standby if the primary is lost.
A quorum write can wait if neither standby can apply it; a client timeout does not establish that the write rolled back.
The latency numbers are illustrative, not production benchmarks.

This uses [PostgreSQL synchronous replication](https://www.postgresql.org/docs/17/warm-standby.html#SYNCHRONOUS-REPLICATION)
already available underneath FerretDB.
The mapping of MongoDB `w: "majority"` to PostgreSQL remote
apply depends on the operator configuring synchronous standbys to match the desired failure model;
AckWeaveDB does not model MongoDB voting members.
It does not apply policies to aggregation `$out`/`$merge`
stages or provide automatic primary failover, sharding, or a custom consensus/transaction protocol.
