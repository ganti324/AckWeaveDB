# AckWeaveDB

AckWeaveDB is an **experimental MongoDB-wire-compatible database** led by [@ganti324](https://github.com/ganti324).
It builds on [FerretDB](#ferretdb-upstream-context) and PostgreSQL with the DocumentDB extension.
Its differentiator is an opt-in **per-collection write-durability policy**: choose primary-local acknowledgment
or wait for PostgreSQL's configured synchronous replicas to apply the write.
AckWeaveDB is a research preview, not production-ready.

## Quickstart

This local development setup runs PostgreSQL/DocumentDB separately from AckWeaveDB.
You need Docker, Go (see [`go.mod`](go.mod) for the required version), and [MongoDB Shell](https://www.mongodb.com/docs/mongodb-shell/).

Start a disposable PostgreSQL/DocumentDB backend:

```sh
docker run --rm --name ackweavedb-postgres \
  -p 127.0.0.1:5432:5432 \
  -e POSTGRES_USER=parrot \
  -e POSTGRES_PASSWORD=parrot-dev-password \
  -e POSTGRES_DB=postgres \
  ghcr.io/ferretdb/postgres-documentdb:17-0.107.0-ferretdb-2.7.0
```

In another terminal, build and run AckWeaveDB from this repository:

```sh
go build -o ./bin/ackweavedb ./cmd/ferretdb
./bin/ackweavedb \
  --listen-addr=127.0.0.1:27017 \
  --postgresql-url='postgres://parrot:parrot-dev-password@127.0.0.1:5432/postgres'
```

Connect with `mongosh` and try a collection using primary-local durability:

```sh
mongosh 'mongodb://parrot:parrot-dev-password@127.0.0.1:27017/' --eval \
  'db.runCommand({create: "orders", durability: "local"}); db.orders.insertOne({_id: 1, status: "ready"}); db.orders.findOne({_id: 1})'
```

This is a disposable local demo, not a secure deployment configuration.
It uses `local` because it has no standby; `quorum` requires PostgreSQL synchronous standbys.

## What is different

`durability` is an AckWeaveDB extension, not a MongoDB option.
`local` acknowledges after the primary flushes its WAL; `quorum` uses PostgreSQL
`synchronous_commit=remote_apply` and waits for PostgreSQL's configured synchronous standby policy.
The first collection using this option creates a metadata table in PostgreSQL's `public` schema,
so the PostgreSQL role needs permission to create tables there.

For insert, update, delete, and find-and-modify commands, AckWeaveDB also supports the `writeConcern.w`
subset `1` and `"majority"`.
These override the collection policy for that operation: `1` requests primary-local WAL
acknowledgment, and `"majority"` requests PostgreSQL synchronous remote apply.
The majority mapping is only as strong as PostgreSQL's configured synchronous standby policy; it is not a
MongoDB replica-set voting implementation.
A non-empty `synchronous_standby_names` is required for quorum/majority writes, otherwise the write
fails rather than silently degrading.

Other `writeConcern` options, including `w: 0`, `j`, and `wtimeoutMS`, are rejected as unsupported.
Collection policies are set at creation and are not yet alterable.
An explicit `create` retry with a different policy is rejected.
Pause application writes to affected namespaces before administrative collection renames or drops.
Neither policy is applied to aggregation `$out`/`$merge`.
Automatic primary failover is not built into AckWeaveDB itself.
Sharding and a new consensus protocol are not implemented.
The [replication lab](lab/replication/README.md) covers write durability and recovery experiments.
The lab requires Go 1.26.12+, Docker Compose v2, and `openssl`.
Run `bash lab/replication/run.sh` from the repository root to reproduce it.
The [write durability design](design/durability.md) explains the acknowledgment contract, failure behavior, and limits.
The separate [failover lab](lab/failover/README.md) demonstrates an experimental externally managed setup.

## Status and security

- AckWeaveDB has no production release.
- The [marketing kit](marketing/README.md) includes a one-pager and launch copy.
- Share quickstart feedback in the [pinned welcome discussion](https://github.com/ganti324/AckWeaveDB/discussions/1).
- Linux builds are [experimental GitHub Actions artifacts](https://github.com/ganti324/AckWeaveDB/actions/workflows/packages.yml), not supported production downloads.
- AckWeaveDB's operator guides for [verified TLS](website/docs/security/tls-connections.md#require-verified-tls),
  [single-database access](website/docs/security/authentication.md#restrict-application-users-to-one-database),
  and [durability monitoring](website/docs/configuration/observability.md#monitor-ackweavedb-durability-separately)
  are maintained in this repository, not on the upstream FerretDB documentation site.
- AckWeaveDB was previously named ParrotDB; old repository URLs redirect.
- PostgreSQL objects such as `parrotdb_collection_durability`, `parrotdb_app_read`, and `parrotdb_app_write`
  keep their names for compatibility with existing deployments.

## FerretDB upstream context

<!-- textlint-disable one-sentence-per-line -->

> [!TIP]
> Looking for FerretDB v1?
> It is [there](https://github.com/FerretDB/FerretDB/tree/main-v1).

<!-- textlint-enable one-sentence-per-line -->

[![Go Reference](https://pkg.go.dev/badge/github.com/FerretDB/FerretDB/v2/ferretdb.svg)](https://pkg.go.dev/github.com/FerretDB/FerretDB/v2/ferretdb)

[![Go](https://github.com/FerretDB/FerretDB/actions/workflows/go.yml/badge.svg?branch=main)](https://github.com/FerretDB/FerretDB/actions/workflows/go.yml)
[![codecov](https://codecov.io/gh/FerretDB/FerretDB/branch/main/graph/badge.svg?token=JZ56XFT3DM)](https://codecov.io/gh/FerretDB/FerretDB)

[![Security](https://github.com/FerretDB/FerretDB/actions/workflows/security.yml/badge.svg?branch=main)](https://github.com/FerretDB/FerretDB/actions/workflows/security.yml)
[![Packages](https://github.com/FerretDB/FerretDB/actions/workflows/packages.yml/badge.svg?branch=main)](https://github.com/FerretDB/FerretDB/actions/workflows/packages.yml)
[![Docs](https://github.com/FerretDB/FerretDB/actions/workflows/docs.yml/badge.svg?branch=main)](https://github.com/FerretDB/FerretDB/actions/workflows/docs.yml)

FerretDB is an open-source alternative to MongoDB.
It is a proxy that converts MongoDB 5.0+ wire protocol queries to SQL
and uses PostgreSQL with [DocumentDB extension](https://github.com/documentdb/documentdb) as a database engine.

```mermaid
flowchart LR
  A["Any application<br>Any MongoDB driver"]
  F{{FerretDB}}
  P[(PostgreSQL<br>DocumentDB extension)]

  A -- "MongoDB protocol<br>BSON" --> F
  F -- "PostgreSQL protocol<br>SQL" --> P
```

## Why do we need FerretDB?

MongoDB was originally an eye-opening technology for many of us developers,
empowering us to build applications faster than using relational databases.
In its early days, its ease-to-use and well-documented drivers made MongoDB one of the simplest database solutions available.
However, as time passed, MongoDB abandoned its open-source roots;
changing the license to [SSPL](https://www.ferretdb.com/sspl) - making it unusable for many open-source and early-stage commercial projects.

Most MongoDB users do not require any advanced features offered by MongoDB;
however, they need an easy-to-use open-source document database solution.
Recognizing this, FerretDB is here to fill that gap.

## Scope and current state

FerretDB is compatible with MongoDB drivers and popular MongoDB tools.
It functions as a drop-in replacement for MongoDB 5.0+ in many cases.
Features are constantly being added to further increase compatibility and performance.

We welcome all contributors.
See our [public roadmap](https://github.com/orgs/FerretDB/projects/2/views/1),
lists of [known differences and supported commands](https://docs.ferretdb.io/migration/compatibility/),
and [contributing guidelines](CONTRIBUTING.md).

## FerretDB upstream quickstart

Run this command to start FerretDB with PostgreSQL, make sure to update `<username>` and `<password>`:

```sh
docker run -d --rm --name ferretdb -p 27017:27017 \
  -e POSTGRES_USER=<username> \
  -e POSTGRES_PASSWORD=<password> \
  ghcr.io/ferretdb/ferretdb-eval:2
```

This command will start a container with FerretDB, pre-packaged PostgreSQL with DocumentDB extension, and MongoDB Shell for quick testing and experiments.
However, it is unsuitable for production use cases because it keeps all data inside and loses it on shutdown.
See our [installation guides](https://docs.ferretdb.io/installation/) for instructions
that don't have those problems.

With that container running, you can:

- Connect to it with any MongoDB client application using the MongoDB URI `mongodb://<username>:<password>@127.0.0.1:27017/`.
- Connect to it using the MongoDB Shell by just running `mongosh`.
  If you don't have it installed locally, you can run `docker exec -it ferretdb mongosh`.
- For PostgreSQL, connect to it by running `docker exec -it ferretdb psql -U <username> postgres`.

You can stop the container with `docker stop ferretdb`.

We also provide binaries and packages for various Linux distributions.
as well as [Go library package](https://pkg.go.dev/github.com/FerretDB/FerretDB/v2/ferretdb)
that embeds FerretDB into your application.
See [our documentation](https://docs.ferretdb.io/installation/) for more details.

## Building and packaging

<!-- textlint-disable one-sentence-per-line -->

> [!NOTE]
> We advise users not to build FerretDB themselves.
> Instead, use binaries, Docker images, or packages provided by us.

<!-- textlint-enable one-sentence-per-line -->

FerretDB could be built as any other Go program,
but a few generated files and build tags could affect it.
See [there](https://pkg.go.dev/github.com/FerretDB/FerretDB/v2/build/version) for more details.

## Managed FerretDB at cloud providers

- [FerretDB Cloud](https://cloud.ferretdb.com/)
- [Civo](https://www.civo.com/marketplace/FerretDB)
- [Tembo](https://tembo.io/docs/tembo-stacks/mongo-alternative)
- [Elestio](https://elest.io/open-source/ferretdb)
- [Cozystack](https://cozystack.io/docs/components/#managed-ferretdb)

## Community

- Website: https://www.ferretdb.com/.
- Blog: https://blog.ferretdb.io/.
- Documentation: https://docs.ferretdb.io/.
- X (Twitter): [@ferret_db](https://x.com/ferret_db).
- Mastodon: [@ferretdb@techhub.social](https://techhub.social/@ferretdb).
- [Slack chat](https://slack.ferretdb.io/) for quick questions.
- [GitHub Discussions](https://github.com/FerretDB/FerretDB/discussions) for longer topics.
- [GitHub Issues](https://github.com/FerretDB/FerretDB/issues) for bugs and missing features.

If you want to contact FerretDB Inc., please use [this form](https://www.ferretdb.com/contact/).
