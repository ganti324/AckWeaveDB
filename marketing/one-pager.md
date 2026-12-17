# AckWeaveDB

**Durability per collection, not per cluster.**

AckWeaveDB is an open-source, MongoDB-wire-compatible document database on PostgreSQL with DocumentDB.
Each collection chooses when a write is acknowledged.

## The problem

Databases usually apply one acknowledgment rule to every write.
Strict settings slow down data that can tolerate loss, such as telemetry and caches.
Loose settings put critical data, such as orders and payments, at risk.

## The AckWeaveDB approach

```js
db.runCommand({ create: "events", durability: "local" }); // ack after primary WAL flush
db.runCommand({ create: "orders", durability: "quorum" }); // ack after synchronous standbys apply
db.orders.insertOne({ _id: 1, total: 42 }, { writeConcern: { w: "majority" } });
```

| Policy   | Acknowledged when                                 | Good for                         |
| -------- | ------------------------------------------------- | -------------------------------- |
| `local`  | The primary flushes the write to its WAL          | Events, logs, caches, sessions   |
| `quorum` | PostgreSQL synchronous standbys apply the write   | Orders, payments, account state  |

## Why teams try it

- **Keep your tools.** MongoDB drivers and `mongosh` connect over the wire protocol.
- **Run on PostgreSQL.** Use the replication, backups, monitoring, and roles you already trust.
- **No silent downgrades.** Quorum writes fail if no synchronous standby is configured.
- **Reproducible.** Labs cover synchronous replication, encrypted point-in-time recovery, and failover.
- **Open source.** Apache 2.0, with attested Linux builds for amd64 and arm64.

## Status

Experimental research preview; not production-ready.
No built-in automatic failover or sharding.
Not affiliated with FerretDB Inc., MongoDB Inc., or the PostgreSQL Global Development Group.

## Try it in five minutes

Follow the [quickstart](https://github.com/ganti324/AckWeaveDB#quickstart) and star or open an issue at
<https://github.com/ganti324/AckWeaveDB>.
