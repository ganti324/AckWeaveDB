# AckWeaveDB social posts

Every link points to the live repository; check the status wording before posting.
Post at most one platform per day so you can answer questions.

## Hacker News (Show HN)

**Title:** Show HN: AckWeaveDB – per-collection write durability for a Mongo-compatible DB on Postgres

**Text:**

I lead AckWeaveDB, an experimental MongoDB-wire-compatible project built from FerretDB on PostgreSQL/DocumentDB.
I'm testing whether choosing write durability per collection is useful for real workloads.

`create: "events", durability: "local"` acknowledges after the primary WAL flush.
`create: "orders", durability: "quorum"` uses synchronous_commit=remote_apply and waits for synchronous standbys.
`writeConcern.w` of 1 or "majority" overrides it per operation.
If you ask for quorum without a synchronous standby, the write fails instead of degrading.

It is a research preview, not production-ready, with no built-in failover or sharding.
CI runs replication, encrypted PITR, and Patroni failover labs.
Try the [quickstart](https://github.com/ganti324/AckWeaveDB#quickstart), then tell me what worked or broke
in the [welcome discussion](https://github.com/ganti324/AckWeaveDB/discussions/1).
For a reproducible two-standby durability and recovery demo, see the
[replication lab](https://github.com/ganti324/AckWeaveDB/tree/main/lab/replication/README.md).

<https://github.com/ganti324/AckWeaveDB>

## Reddit (r/PostgreSQL, r/mongodb, r/Database)

**Title:** I built a MongoDB-wire-compatible DB on Postgres where each collection picks its own durability

**Text:**

AckWeaveDB is an experimental project built from FerretDB.
You create a collection with `durability: "local"` (ack after primary WAL flush)
or `durability: "quorum"` (ack after synchronous standbys apply the write).
Your Mongo driver keeps working, and operations stay plain PostgreSQL replication and backups.

It is not production-ready, and it is not a drop-in MongoDB replacement.
I'm looking for people to try the five-minute quickstart and tell me what breaks:
<https://github.com/ganti324/AckWeaveDB#quickstart>

## LinkedIn

Most databases pick one answer to "when is a write safe?" for every piece of data you store.

That never fit the applications I've worked on: click events don't need the same guarantees as payments.

So I built AckWeaveDB, an open-source, MongoDB-wire-compatible database on PostgreSQL where each collection
chooses its own durability:
⚡ `local`: acknowledge after the primary's write-ahead log flush
🛡️ `quorum`: acknowledge after synchronous standbys apply the write
🚫 no silent downgrades: quorum writes fail if no standby is configured

It's an experimental research preview today.
If you work on databases, platform engineering, or data-heavy applications, I'd value your feedback.

👉 <https://github.com/ganti324/AckWeaveDB>

\#databases #PostgreSQL #MongoDB #OpenSource #DistributedSystems

## X / Bluesky thread

<!-- textlint-disable one-sentence-per-line -->

1/ Your events table and your payments table probably shouldn't share a durability rule.
AckWeaveDB lets each collection pick its own. 🧵

2/ It's a MongoDB-wire-compatible DB built from FerretDB on PostgreSQL/DocumentDB.
`durability: "local"` → ack after primary WAL flush.
`durability: "quorum"` → ack after synchronous standbys apply.

3/ Per-operation override with `writeConcern.w: 1 | "majority"`.
Ask for quorum without a sync standby and the write fails. No silent downgrades.

4/ Research preview, Apache 2.0, with replication, encrypted PITR, and failover labs in CI.
Try it and tell me what breaks: <https://github.com/ganti324/AckWeaveDB>

<!-- textlint-enable one-sentence-per-line -->

## GitHub Discussions announcement

**Title:** Welcome to AckWeaveDB, and what we want to learn

AckWeaveDB explores one idea: write durability should be a per-collection choice.
Start with the [quickstart](https://github.com/ganti324/AckWeaveDB#quickstart), then tell us:

1. Which of your collections would use `local`, and which would use `quorum`?
2. Which MongoDB features block you from trying it?
3. What evidence would you need before running it in production?
