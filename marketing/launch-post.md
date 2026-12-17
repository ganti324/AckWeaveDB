# Introducing AckWeaveDB: durability per collection, not per cluster

Every database answers one question for you: when is a write safe enough to acknowledge?
Most answer it once, for the whole cluster.
AckWeaveDB, an experimental open-source project, lets each collection answer it for itself.

## One rule never fits every collection

A typical application stores very different data side by side.
Click events and session caches can lose the last few writes during a crash without anyone noticing.
Orders, payments, and account balances cannot.

With a single cluster-wide rule, you either pay replication latency on every event
or accept weaker guarantees for every order.
Teams often work around this by running two databases, which doubles the operational work.

## What AckWeaveDB does

AckWeaveDB is a MongoDB-wire-compatible database built from FerretDB on PostgreSQL with the DocumentDB extension.
It adds a `durability` option when you create a collection:

```js
db.runCommand({ create: "events", durability: "local" });
db.runCommand({ create: "orders", durability: "quorum" });
```

- `local` acknowledges after the primary flushes the write to its write-ahead log.
- `quorum` uses PostgreSQL `synchronous_commit=remote_apply` and waits until the configured
  synchronous standbys apply the write.

Individual insert, update, delete, and find-and-modify commands can override the collection policy with
`writeConcern.w` of `1` or `"majority"`.

One design rule matters most: **AckWeaveDB never silently weakens a guarantee.**
If you request quorum and PostgreSQL has no synchronous standby configured, the write fails.

## Why build on PostgreSQL

PostgreSQL already has mature synchronous replication, point-in-time recovery, monitoring, and role-based access.
AckWeaveDB reuses all of it instead of inventing a new replication protocol.
Application teams keep the MongoDB driver and document model; operators keep PostgreSQL.

## Tested in the open

The repository's hosted CI runs reproducible labs:

- synchronous replication with per-collection durability checks,
- encrypted, off-host point-in-time recovery,
- an externally managed failover setup with Patroni and etcd,
- binary upgrade and rollback rehearsals.

Linux builds for amd64 and arm64 are produced with build attestations.

## What it is not, yet

AckWeaveDB is a research preview and has no production release.
It is not a drop-in replacement for MongoDB, it does not perform automatic failover by itself,
and it does not implement sharding or a new consensus protocol.
Collection policies are fixed at creation for now.

## Try it

The [quickstart](https://github.com/ganti324/AckWeaveDB#quickstart) starts a disposable backend with Docker,
builds AckWeaveDB, and connects with `mongosh` in a few minutes.

We want to hear which durability contracts your applications actually need.
Open an issue or discussion at <https://github.com/ganti324/AckWeaveDB>, and star the repository to follow along.

AckWeaveDB is an independent Apache 2.0 project built from FerretDB.
It is not affiliated with or endorsed by FerretDB Inc., MongoDB Inc., or the PostgreSQL Global Development Group.
