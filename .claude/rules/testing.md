# Testing

- See a new test fail on purposely broken code before relying on it.

  Why: a test that cannot fail proves nothing.

- Never delete, skip or loosen a failing test to get a green run.

  Why: a red test shows a mistake, and a deleted one hides it.

- Take limits from official documentation where it has one. Otherwise set our own, and say that it is ours.

  Why: a documented limit is easier to trust than one we made up, and readers can tell the two apart.

## Tests

| Test | Checks | Runs | Command |
| --- | --- | --- | --- |
| Tests in `src` | single parts, and the samples against stored results of Miniflux | every pull request | `blood test` |
| Damaged input | that broken documents never crash the program | every pull request | `blood test -k damaged --seeds 2000` |
| Comparison | that both programs give the same for samples, damaged copies, redirects and failing servers | every pull request | see below |
| Database comparison | that both programs migrate every older version alike, also when a migration fails, is stopped, or runs twice at once, and read `DATABASE_URL` alike | every pull request | see below |

The comparison needs Go. The source of Miniflux goes to a folder outside of this one:

```sh
scripts/build-miniflux.sh /tmp/miniflux build/miniflux
blood build -o build/miniflux_blood
go run ./cmd/compare -ours build/miniflux_blood -theirs build/miniflux -damaged 200
```

The database comparison needs the same two programs, `psql`, `pg_dump`, and a PostgreSQL server on which it may create databases. Their names start with `compare_database_`:

```sh
DATABASE_URL=postgres://ada:secret@localhost/postgres?sslmode=disable go run ./cmd/compare-database -ours build/miniflux_blood -theirs build/miniflux
```

`-update` stores what Miniflux reads from the samples. Use it after adding a sample that both programs read alike, never to make a test green.
