# AckWeaveDB messaging guide

## Positioning statement

For teams that want MongoDB-style documents on PostgreSQL, AckWeaveDB is an experimental
MongoDB-wire-compatible database that lets each collection choose its own write-durability contract.
Unlike databases with one cluster-wide acknowledgment rule, AckWeaveDB lets a clickstream collection
acknowledge after a local WAL flush while an orders collection waits for synchronous standbys,
in the same database.

## Name

AckWeaveDB: weave the acknowledgment ("ack") rule your data needs into each collection.

## Taglines

<!-- textlint-disable one-sentence-per-line -->

- Durability per collection, not per cluster.
- Choose how each write is acknowledged.
- Mongo-style documents. PostgreSQL durability. Your rules per collection.
- Fast where you can be. Safe where you must be.

<!-- textlint-enable one-sentence-per-line -->

## Elevator pitches

### Ten seconds

AckWeaveDB is an open-source, MongoDB-wire-compatible database on PostgreSQL where every collection
picks its own write-durability policy.

### Thirty seconds

Most databases make you choose one durability tradeoff for the whole cluster.
AckWeaveDB, built from FerretDB on PostgreSQL with DocumentDB, lets you choose per collection:
`local` acknowledges after the primary flushes its WAL, and `quorum` waits until PostgreSQL's
synchronous standbys apply the write.
Your existing MongoDB drivers and `mongosh` talk to it over the wire protocol,
and operations stay on PostgreSQL tooling you already know.

### Two minutes

Distributed databases bake in one answer to "when is a write safe?"
That answer is wrong for somebody: telemetry pays for safety it does not need, and payments risk
losing data if the default is too loose.

AckWeaveDB is an independent experimental project built from FerretDB that makes durability a per-collection choice.
Create a collection with `durability: "local"` or `durability: "quorum"`, and every write to it follows
that contract.
Individual operations can override it with `writeConcern.w` of `1` or `"majority"`.
If you ask for quorum and no synchronous standby is configured, the write fails instead of quietly
downgrading.

Because the storage engine is PostgreSQL with the DocumentDB extension, you keep PostgreSQL replication,
backups, monitoring, and access control.
The repository includes reproducible labs for synchronous replication, encrypted point-in-time
recovery, and externally managed failover with Patroni and etcd.
It is a research preview today, and we are looking for teams to try it and tell us what breaks.

## Audiences and what they care about

| Audience                         | Message                                                                     |
| -------------------------------- | --------------------------------------------------------------------------- |
| Backend engineers using MongoDB  | Keep your driver and document model; pick durability per collection.        |
| PostgreSQL operators and DBAs    | Documents for app teams, with the replication and backups you already run.  |
| Platform and SRE teams           | Explicit, testable durability contracts; no silent degradation on quorum.   |
| Database researchers and students | A small, readable change to a real database, with labs to reproduce results. |

## Proof points

- Per-collection `local` and `quorum` policies, set when the collection is created.
- `writeConcern.w` of `1` and `"majority"` per operation for insert, update, delete, and find-and-modify.
- Quorum writes fail rather than degrade when synchronous standbys are not configured.
- Hosted CI labs for synchronous replication, encrypted point-in-time recovery, failover, and rollback.
- Attested Linux builds for amd64 and arm64 from GitHub Actions.
- Apache 2.0 license.

## Frequently asked questions

### Is it production-ready?

No.
AckWeaveDB is an experimental research preview with no production release.

### Is it a drop-in MongoDB replacement?

No.
It speaks the MongoDB wire protocol through FerretDB, so many drivers and tools work,
but not every MongoDB feature is supported.
Other `writeConcern` options such as `w: 0`, `j`, and `wtimeoutMS` are rejected.

### Does it do automatic failover or sharding?

Not by itself.
The failover lab shows an externally managed setup with Patroni and etcd.
Sharding and a new consensus protocol are not implemented.

### How does `quorum` relate to MongoDB majority?

It maps to PostgreSQL `synchronous_commit=remote_apply`, so it is only as strong as your
`synchronous_standby_names` setting.
It is not a MongoDB replica-set voting implementation.

### Who makes it?

AckWeaveDB is an independent open-source project built from FerretDB.
It is not affiliated with or endorsed by FerretDB Inc., MongoDB Inc., or the PostgreSQL Global Development Group.

## Claims to avoid

- "Production-ready", "enterprise-grade", or "battle-tested".
- "Drop-in replacement for MongoDB" or "100% compatible".
- "Faster than MongoDB" or any benchmark claim without a published, reproducible benchmark.
- "Automatic failover", "sharding", or "consensus" as built-in features.
