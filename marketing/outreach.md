# AckWeaveDB launch follow-through

The GitHub-side announcement is live in [Discussions](https://github.com/ganti324/AckWeaveDB/discussions/1).
The repository is public, but still marked as a fork.
Use the ready-to-post copy in [social-posts.md](social-posts.md) for your own accounts.

## Manual GitHub actions

### Request a fork detachment

GitHub does not expose a supported `gh` or REST command to detach this fork.
Ask [GitHub Support](https://support.github.com/contact) to detach `ganti324/AckWeaveDB`
from the `FerretDB/FerretDB` fork network, so it is indexed as an independent repository.
Ask Support to confirm what happens to stars, issues, actions history, and existing forks before they make the change.

Suggested request:

> Please detach the public repository `ganti324/AckWeaveDB` from the `FerretDB/FerretDB` fork network.
> It is an independently maintained Apache-2.0 experimental project with its own name, scope, and roadmap.
> Please confirm whether detaching preserves the repository's history, stars, issues, actions, and redirects,
> and let me know if you need anything else before proceeding.

Do not change visibility as a workaround; that can have unexpected consequences.

## User discovery

Before broad promotion, speak with a few MongoDB application engineers and PostgreSQL operators.
Ask for examples from recent work rather than hypothetical interest in a new database.

- What happened the last time different data in one application needed different write acknowledgments?
- What do you use today to handle that, and what operational or application cost does it add?
- Which data loss and write-latency trade-offs matter for that workload?
- What compatibility, recovery, or operating requirement would block a trial?
- What evidence would you need before trying this with non-production data?

Record the current workaround and the user's own terminology.
Do not treat polite interest or a hypothetical "would you use this?" as evidence of demand.

### Set the repository social preview

The repository API and `gh repo edit` do not expose social-preview image upload.
In GitHub, open **Settings → General → Social preview → Edit**, then upload
[`social-card.png`](social-card.png) from this folder and save.

## External launch checklist

Post from your own accounts and follow each site's self-promotion rules.
The browser session used to prepare this kit was not signed in, and no external account-posting tool is available here,
so no LinkedIn, Hacker News, Reddit, X, or Bluesky post has been published on your behalf.

1. LinkedIn: use the LinkedIn post in [social-posts.md](social-posts.md).
2. Hacker News: use its Show HN title and body; post on a weekday morning US Eastern time and stay available for discussion.
3. Reddit: check the current rules in each target community before posting; start with r/PostgreSQL.
4. X or Bluesky: use the four-post thread in [social-posts.md](social-posts.md).
5. Blog: publish [launch-post.md](launch-post.md) on dev.to or Medium, then share the link.
6. Answer comments, issues, and discussion replies; do not solicit votes.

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
