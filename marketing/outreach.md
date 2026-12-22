# AckWeaveDB launch follow-through

The GitHub-side announcement is live in [Discussions](https://github.com/ganti324/AckWeaveDB/discussions/1).
The public repository is now independent of the FerretDB fork network.
GitHub reports it as a standalone repository, the welcome discussion remains pinned, and the repository social preview loads.
Existing Actions runs are still visible.
Use the ready-to-post copy in [social-posts.md](social-posts.md) for your own accounts.

## User discovery

Before broad promotion, invite a few MongoDB application engineers and PostgreSQL operators to short interviews.
Ask for examples from recent work rather than hypothetical interest in a new database.

- What happened the last time different data in one application needed different write acknowledgments?
- What do you use today to handle that, and what operational or application cost does it add?
- Which data loss and write-latency trade-offs matter for that workload?
- What compatibility, recovery, or operating requirement would block a trial?
- What evidence would you need before trying this with non-production data?

Record the current workaround and the user's own terminology.
Do not treat polite interest or a hypothetical "would you use this?" as evidence of demand.

Ask permission before taking notes that identify someone, and do not record a conversation without separate consent.
No interviews have been scheduled or conducted.

Optional invitation draft:

> I'm researching how teams handle different write-acknowledgment needs across collections.
> Would you be open to a short 15-minute conversation about your current approach and what evidence you would need
> before trying an experimental database?
> This is research, not a sales pitch, and it's completely fine to decline.

## External launch checklist

The copy is still draft material.
No LinkedIn, Hacker News, Reddit, X, or Bluesky post has been published.
Before posting, check the current self-promotion rules for that platform and be ready to answer questions.

1. LinkedIn: use the LinkedIn post in [social-posts.md](social-posts.md).
2. Hacker News: use its Show HN title and body; post on a weekday morning US Eastern time and stay available for discussion.
3. Reddit: check the current rules in each target community before posting; start with r/PostgreSQL.
4. X or Bluesky: use the four-post thread in [social-posts.md](social-posts.md).
5. Blog: publish [launch-post.md](launch-post.md) on dev.to or Medium, then share the link.
6. Answer comments, issues, and discussion replies; do not solicit votes.

## Experimental release readiness

No GitHub Release has been published.
The five-, ten-, twenty-, and forty-shard YugabyteDB layouts exceeded the safe tablet-replica maximum of 1,300.
The current workflow uses 80 YugabyteDB shards, capped at 20 parallel integration jobs, to reduce per-job table accumulation.
Passing docs, lab, test-script, security, package, and CTS workflows does not replace a successful Go workflow
on the candidate commit.
Do not tag a release until the candidate commit passes the complete Go workflow.
Recheck the workflow on the candidate commit before preparing a clearly labeled experimental prerelease;
that label is not a claim of production readiness.

## Newsletter pitch

<!-- textlint-disable one-sentence-per-line -->

Postgres Weekly is active and relevant. DB Weekly is archived and no longer published,
so do not pitch DB Weekly. Cooperpress lists `editor@cooperpress.com` for editorial contact.
Send this yourself and include a link to the public repository.

**Subject:** Submission for Postgres Weekly: per-collection write durability with AckWeaveDB

> Hi Postgres Weekly editors,
>
> AckWeaveDB is an experimental, Apache-2.0 MongoDB-wire-compatible project built from FerretDB on PostgreSQL
> with the DocumentDB extension. Its research focus is per-collection write durability: `local` acknowledges
> after the primary WAL flush, while `quorum` waits for PostgreSQL synchronous standbys to apply the write.
> If quorum is requested without a synchronous standby, the write fails rather than silently degrading.
>
> This is a research preview, not production-ready. The source, quickstart, and reproducible replication and
> recovery labs are at https://github.com/ganti324/AckWeaveDB.
> If this fits a future issue, please consider it. Thank you.
>
> [Your name]

<!-- textlint-enable one-sentence-per-line -->

## Talk proposal

Use this abstract for a local PostgreSQL meetup or a conference CFP.
Tailor the length and format to the CFP.

**Title:** Durability per collection: an experiment with MongoDB wire protocol on PostgreSQL

**Abstract:** Most databases make one write-acknowledgment tradeoff for an entire deployment.
<!-- textlint-disable one-sentence-per-line -->

But an application's event stream and payment records rarely need the same durability contract.
This talk presents AckWeaveDB, an experimental FerretDB-based project that makes PostgreSQL's local-WAL
and synchronous-standby acknowledgment choices explicit per collection.
We will trace a write from the MongoDB wire protocol to PostgreSQL `synchronous_commit=remote_apply`,
show why a quorum request must fail when no synchronous standby is configured,
and walk through reproducible labs for replication, encrypted point-in-time recovery, and externally managed failover.
The talk distinguishes PostgreSQL synchronous replication from MongoDB replica-set voting and discusses the limits:
this research preview is not production-ready and does not implement sharding or automatic failover.

**Audience:** PostgreSQL operators, application engineers, and distributed-systems practitioners.
**Format:** 20-minute talk plus questions; adaptable to a shorter meetup slot.

<!-- textlint-enable one-sentence-per-line -->

## Listings and directories

Do not submit to curated database lists until the project meets their inclusion rules.
For each target, read its current contribution guide, confirm that research previews are eligible,
and submit an accurate description that says experimental and not production-ready.
DBDB.io is a curated reference, not a generic launch directory; ask its maintainers about eligibility
before opening a contribution.
