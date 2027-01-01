# Miniflux in Blood

An experimental rewrite of [Miniflux](https://github.com/miniflux/v2), a feed reader server, in
[Blood](https://github.com/anomalyco/blood). It has no official connection to the Miniflux project. If you want to read
feeds, use the original.

The reference is [Miniflux 2.3.7](https://github.com/miniflux/v2/tree/2.3.7). So far it reads one feed in RSS, Atom
or JSON Feed, and migrates the database:

```sh
blood pkg fetch
blood build -o build/miniflux_blood
build/miniflux_blood https://example.org/feed.xml
```

It writes the feed as JSON. Like Miniflux, it refuses addresses in private networks unless
`FETCHER_ALLOW_PRIVATE_NETWORKS=1` is set.

`-migrate` brings a PostgreSQL database to the version of Miniflux 2.3.7. Each of the two programs can go on with a
database of the other one.

```sh
DATABASE_URL="postgres://ada:secret@localhost/miniflux?sslmode=disable" build/miniflux_blood -migrate
```

| Variable | Meaning | Default |
| --- | --- | --- |
| `DATABASE_URL` | The database, as a URL or as pairs such as `user=ada dbname=miniflux`. `PGPASSWORD` and the other variables of PostgreSQL fill in what it leaves out. | the one of Miniflux |
| `DATABASE_URL_FILE` | A file with the value for `DATABASE_URL`. | |
| `DATABASE_MIN_CONNS` | How many connections stay open. | 1 |
| `DATABASE_MAX_CONNS` | How many connections there can be. | 20 |
| `DATABASE_CONNECTION_LIFETIME` | After how many minutes a connection is replaced. | 5 |

[Differences from Miniflux](docs/differences.md) lists what does not work as in the original.

## License

[Apache 2.0](LICENSE), the license of Miniflux. Files translated from Miniflux, which is copyright The Miniflux
Authors, say so at the top. Files that follow the standard library of Go or its `golang.org/x` modules carry its
notice, and its [BSD license](LICENSES/BSD-3-Clause.txt) is here as well. The same goes for files that follow
[lib/pq](https://github.com/lib/pq), the PostgreSQL client of Miniflux, and its [MIT license](LICENSES/MIT.txt).
