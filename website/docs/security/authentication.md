---
sidebar_position: 1
slug: /security/authentication/ # referenced in FerretDB code in error messages
description: Learn to use authentication mechanisms
---

# Authentication

Authentication is the process of validating a user's identity to prevent database access from users without valid credentials.
It is enabled by default.

FerretDB does not store authentication information (usernames and passwords) itself.
Instead, it relies entirely on PostgreSQL's authentication mechanisms.
All user credentials are stored and managed by PostgreSQL.

:::note
FerretDB only connects to PostgreSQL with DocumentDB extension.
Make sure this is setup correctly.
:::

The following diagram illustrates the authentication process:

```mermaid
sequenceDiagram
   alt Authenticated User
       Client->>FerretDB: Send Credentials
       FerretDB->>PostgreSQL: Forward Credentials
       PostgreSQL-->>FerretDB: Validate and Respond
       FerretDB-->>Client: Authentication Success
       Client->>FerretDB: Query Data
       FerretDB->>PostgreSQL: Forward Query
       PostgreSQL-->>FerretDB: Return Data
       FerretDB-->>Client: Return Data
   else Anonymous User
       Client->>FerretDB: Connect (No Credentials)
       FerretDB-->>Client: Connection Successful
       Client->>FerretDB: Query Data
       FerretDB->>PostgreSQL: Forward Request
       PostgreSQL-->>FerretDB: Denied (No Authentication)
       FerretDB-->>Client: Access Denied
   end
```

As shown in the diagram above, FerretDB forwards the user credentials to PostgreSQL for validation.
PostgreSQL validates the credentials against its user information and sends the result back to FerretDB which then responds to the client.
An anonymous client may still connect to FerretDB without authentication, but they cannot access or perform actions on the database.

To access the database, a client must provide valid user credentials.
These credentials (e.g., username and password) must already exist in PostgreSQL.

At the moment, only `SCRAM-SHA-256` authentication mechanism is supported on the client.

## Create users for authenticated connections

To create users for authenticated connections, there are two options:

- Create users directly from within PostgreSQL
- Use the `createUser` command to create PostgreSQL users from within FerretDB.

### Create users directly with PostgreSQL

You may create new users directly from within PostgreSQL using the `CREATE USER` command.
If you access PostgreSQL through the `psql` command-line tool or any other client, you can create a new user with the following command:

```sql
CREATE USER newuser WITH PASSWORD 'newpassword';"
```

Once the user is created, you may connect to FerretDB using the new user credentials:

```sh
mongodb://newuser:newpassword@127.0.0.1:27017/
```

(See [PostgreSQL documentation for more informartion on creating users](https://www.postgresql.org/docs/current/sql-createuser.html)).

### Create users with FerretDB

All users created within FerretDB are stored as PostgreSQL users.
You may create new PostgreSQL users directly within FerretDB using the `createUser` command.
When authentication is enabled, `createUser`, `updateUser`, `dropUser`, `dropAllUsersFromDatabase`,
and `usersInfo` require the client to authenticate as a PostgreSQL superuser.

:::warning
By default, AckWeaveDB does not enforce role-based restrictions on application data.
The optional single-database policy below is not a multi-tenant authorization boundary.
When `createUser` is called with empty or omitted roles, AckWeaveDB assigns `readAnyDatabase`, not PostgreSQL superuser privileges.
Explicitly assigning the supported `clusterAdmin` and `readWriteAnyDatabase` role pair still grants PostgreSQL `SUPERUSER`.
Do not assign this pair to application users.
Keep PostgreSQL inaccessible to application clients and restrict it to trusted AckWeaveDB hosts.
Audit previously created users for unintended PostgreSQL superuser privileges.
:::

The following MongoDB Shell example is for a disposable development instance only:

```js
db.createUser({
  user: 'newuser',
  pwd: 'newpassword',
  roles: []
})
```

You may then connect to FerretDB using the new user credentials:

```sh
mongodb://newuser:newpassword@127.0.0.1:27017/
```

## Restrict application users to one database

For a deployment serving one application database, set `--application-database=orders` together with
[`--require-secure-transport`](tls-connections.md#require-verified-tls).
For the embedded API, set `ApplicationDatabase` and `RequireSecureTransport` in `ferretdb.Config`.

Create these authorization groups in PostgreSQL, then grant the appropriate group to each application login:

```sql
CREATE ROLE parrotdb_app_read NOLOGIN;
CREATE ROLE parrotdb_app_write NOLOGIN;
GRANT parrotdb_app_read TO reporting_login;
GRANT parrotdb_app_write TO application_login;
```

In this mode, `parrotdb_app_read` allows `find`, `count`, `distinct`, cursor operations, `listCollections`, and
`listIndexes` in the configured database.
`parrotdb_app_write` additionally allows inserts, updates, deletes, and `findAndModify`.
Writers can implicitly create collections by inserting documents.
Users without either membership cannot access data.
Grants and revocations are checked on each protected command and do not require reconnecting.
PostgreSQL superusers retain administrative access.
Use an administrator for schema changes and commands not
covered by this policy, such as aggregation.
Aggregation and administrative commands are denied to application users
rather than assuming they only access the configured database.

These are PostgreSQL group memberships, not MongoDB role definitions.
Applications sharing this deployment share the configured database; the policy does not isolate collections,
documents, tenants, or direct PostgreSQL access.
Keep PostgreSQL private and keep application logins non-superuser.
Enable the policy on every AckWeaveDB instance that accepts application traffic for the backend.
Do not roll back to a binary without this policy while application clients still have access.

## Disable authentication

Since FerretDB relies on PostgreSQL for authentication, disabling authentication essentially means that any user may access your data.

To disable authentication, set the `FERRETDB_AUTH` environment variable to `false` or pass the `--no-auth` flag when starting FerretDB.

Disabling authentication is not recommended for production environments.

## Set up PostgreSQL connection

To connect to PostgreSQL, set the `FERRETDB_POSTGRESQL_URL` environment variable or pass the `--postgresql-url` flag when starting FerretDB.

Ensure that PostgreSQL is set up with the appropriate user credentials, either through direct SQL configuration or any other means.
For example, you may set up PostgreSQL user credentials with Docker Compose.

:::note
FerretDB requires a `postgres` database to be initialized for setting up the connection.
:::

For example, the following Docker compose file initializes the PostgreSQL server with the user credentials and connects FerretDB to PostgreSQL:

```yaml
services:
  postgres:
    image: ghcr.io/ferretdb/postgres-documentdb:17
    environment:
      POSTGRES_USER: username
      POSTGRES_PASSWORD: password
      POSTGRES_DB: postgres
    volumes:
      - ./data:/var/lib/postgresql/data

  ferretdb:
    image: ghcr.io/ferretdb/ferretdb:2
    restart: on-failure
    ports:
      - 27017:27017
    environment:
      FERRETDB_POSTGRESQL_URL: postgres://username:password@postgres:5432/postgres

networks:
  default:
    name: ferretdb
```

In this example, FerretDB establishes a connection to PostgreSQL using the specified connection string (`postgres://username:password@postgres:5432/postgres`).

If authentication is enabled, a valid PostgreSQL user credential must be provided in the connection URI to access the database (e.g., `mongodb://username:password@@127.0.0.1:27017/`).

:::warning
For local connections, including those configured via Docker Compose, PostgreSQL may use `trust` authentication; even if a `POSTGRES_PASSWORD` is set, any user with access to the PostgreSQL server may connect to the database without a password.
Read more on [trust authentication](https://www.postgresql.org/docs/current/auth-trust.html) to learn how to secure your database.
:::
