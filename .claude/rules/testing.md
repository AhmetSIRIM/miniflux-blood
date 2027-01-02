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
| Tests in `cmd` | the parts of the comparisons that no comparison shows | every pull request | `go test ./cmd/...` |
| Damaged input | that broken documents never crash the program | every pull request | `blood test -k damaged --seeds 2000` |
| Comparison | that both programs give the same for samples, damaged copies, redirects and failing servers | every pull request | see below |
| Comparison of the rules | that the rules for entries do the same in both programs, and that patterns find what they find in Go | every pull request | see below |
| Comparison of the servers | that both answer the same requests alike, with the same lines in their logs | every pull request | see below |
| API tests of Miniflux | that our server passes them for what it has | every pull request | see below |
| Database comparison | that both programs migrate every older version alike, also when a migration fails, is stopped, or runs twice at once, and read `DATABASE_URL` alike | every pull request | see below |

The comparison needs Go. The source of Miniflux goes to a folder outside of this one:

```sh
scripts/build-miniflux.sh /tmp/miniflux build/miniflux
blood build -o build/miniflux_blood
go run ./cmd/compare -ours build/miniflux_blood -theirs build/miniflux -damaged 200
```

With `-rules`, `cmd/compare` makes up patterns, texts, rules and entries. `src/comparison` is a program for this only, which applies our rules to them:

```sh
blood build miniflux_blood.comparison.main -o build/comparison
go run ./cmd/compare -ours build/comparison -theirs build/miniflux -rules
```

The database comparison needs the same two programs, `psql`, `pg_dump`, and a PostgreSQL server on which it may create databases. Their names start with `compare_database_`:

```sh
DATABASE_URL=postgres://ada:secret@localhost/postgres?sslmode=disable go run ./cmd/compare-database -ours build/miniflux_blood -theirs build/miniflux
```

With `-database`, `cmd/compare` compares the servers. It makes two databases with names that start with `w_srv_compare_`, and removes them. A difference that is known has its reason in `cmd/compare/requests.go`, and the command also fails if it is gone. With `-part`, it compares only one of its parts, and each of them runs in a job of its own for a pull request. The tests of Miniflux need an empty database:

```sh
go run ./cmd/compare -ours build/miniflux_blood -theirs build/miniflux -database "postgres://ada:secret@localhost/postgres?sslmode=disable"
TEST_DATABASE_URL="postgres://ada:secret@localhost/empty?sslmode=disable" scripts/test-api.sh /tmp/miniflux build/miniflux_blood
```

`-update` stores what Miniflux reads from the samples. Use it after adding a sample that both programs read alike, never to make a test green.
