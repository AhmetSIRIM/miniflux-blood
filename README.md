# Miniflux in Blood

An experimental rewrite of [Miniflux](https://github.com/miniflux/v2), a feed reader server, in
[Blood](https://github.com/anomalyco/blood). It has no official connection to the Miniflux project. If you want to read
feeds, use the original.

The reference is [Miniflux 2.3.7](https://github.com/miniflux/v2/tree/2.3.7). So far it reads one feed in RSS, Atom or
JSON Feed, migrates the database, and serves the beginning of the REST API: the health checks, the login, the users, the
API keys, the categories, the feeds with the icons in the database, whether a service for saved entries is on, and the
version. It can add a feed with its entries, but not fetch it again or find its icon. The API does not show entries yet,
and there are no web pages.

```sh
blood pkg fetch
blood build -o build/miniflux_blood
build/miniflux_blood https://example.org/feed.xml
```

It writes the feed as JSON. The last entry comes first, because Miniflux stores them in that order. Like Miniflux, it
refuses addresses in private networks unless `FETCHER_ALLOW_PRIVATE_NETWORKS=1` is set.

`-migrate` brings a PostgreSQL database to the version of Miniflux 2.3.7. Each of the two programs can go on with a
database of the other one.

```sh
DATABASE_URL="postgres://ada:secret@localhost/miniflux?sslmode=disable" build/miniflux_blood -migrate
```

Without an argument, the program is the server. This creates the database of a new one, and its first user:

```sh
export DATABASE_URL="postgres://ada:secret@localhost/miniflux?sslmode=disable"
RUN_MIGRATIONS=1 CREATE_ADMIN=1 ADMIN_USERNAME=ada ADMIN_PASSWORD=secret123 build/miniflux_blood
```

```sh
curl -u ada:secret123 http://127.0.0.1:8080/v1/me
```

```sh
curl -u ada:secret123 -H "Content-Type: application/json" -d '{"feed_url":"https://example.org/feed.xml"}' http://127.0.0.1:8080/v1/feeds
```

It has no TLS, so put it behind a proxy that has if others can reach it.

After many large answers at the same time, such as lists of thousands of feeds, the server keeps a lot of memory for the
next ones. On Linux with glibc, `MALLOC_MMAP_THRESHOLD_=131072` in the environment makes that less. What it does to the
speed is not measured.

| Variable | Meaning | Default |
| --- | --- | --- |
| `DATABASE_URL` | The database, as a URL or as pairs such as `user=ada dbname=miniflux`. `PGPASSWORD` and the other variables of PostgreSQL fill in what it leaves out. | the one of Miniflux |
| `DATABASE_URL_FILE` | A file with the value for `DATABASE_URL`. | |
| `DATABASE_MIN_CONNS` | How many connections stay open. | 1 |
| `DATABASE_MAX_CONNS` | How many connections there can be. | 20 |
| `DATABASE_CONNECTION_LIFETIME` | After how many minutes a connection is replaced. | 5 |
| `RUN_MIGRATIONS` | `1` migrates the database at the start of the server. | `0` |
| `CREATE_ADMIN` | `1` creates the user in `ADMIN_USERNAME` and `ADMIN_PASSWORD`, or in the files that `ADMIN_USERNAME_FILE` and `ADMIN_PASSWORD_FILE` name, unless it exists. | `0` |
| `LISTEN_ADDR` | One or more addresses such as `127.0.0.1:8080`, with commas in between. Without a host, every address of the computer. | `127.0.0.1:8080` |
| `PORT` | A port on every address of the computer, in place of `LISTEN_ADDR`. | |
| `BASE_URL` | The address of the server for its users. Its path comes before the one of every page, except for `/liveness`, `/healthz`, `/readiness` and `/readyz`. | `http://localhost` |
| `HTTPS`, `DISABLE_HSTS` | `HTTPS=1` says that the proxy has TLS, so browsers are told to use only that. `DISABLE_HSTS=1` does not tell them. | `0` |
| `HTTP_SERVER_TIMEOUT` | How many seconds a connection can be without a request, or an answer can take. | 300 |
| `HTTP_SERVER_MAX_BODY_SIZE` | The largest body of a request in MiB. A longer one is refused. The pages so far take at most 1 MiB, also if this is larger. | 15 |
| `HTTP_CLIENT_TIMEOUT` | How many seconds another server has to send a feed. | 20 |
| `HTTP_CLIENT_MAX_BODY_SIZE` | The largest feed in MiB. | 15 |
| `POLLING_SCHEDULER` | When a feed is due again after a refresh: `round_robin` has the same interval for all, and `entry_frequency` a shorter one for feeds with more entries. | `round_robin` |
| `SCHEDULER_ROUND_ROBIN_MIN_INTERVAL`, `SCHEDULER_ROUND_ROBIN_MAX_INTERVAL` | The interval in minutes, and the longest one that a feed or its server can ask for. | 60, 1440 |
| `SCHEDULER_ENTRY_FREQUENCY_MIN_INTERVAL`, `SCHEDULER_ENTRY_FREQUENCY_MAX_INTERVAL` | The shortest and the longest interval in minutes for `entry_frequency`. | 5, 1440 |
| `SCHEDULER_ENTRY_FREQUENCY_FACTOR` | How often a feed is due for each of its entries in a week. | 1 |
| `HTTP_CLIENT_USER_AGENT` | How the program names itself to other servers. | its own name |
| `FETCHER_ALLOW_PRIVATE_NETWORKS` | `1` allows feeds on servers in private networks. Every user can add one then. | `0` |
| `DISABLE_API` | `1` turns the API off. | `0` |
| `DISABLE_LOCAL_AUTH` | `1` only lets keys in, and no passwords. Like Miniflux, it needs `WEBAUTHN=1` or a service in `OAUTH2_PROVIDER` next to it, although there are no web pages to log in with yet. | `0` |
| `YOUTUBE_EMBED_URL_OVERRIDE` | What comes before the number of a YouTube video in the address of its player. | `https://www.youtube-nocookie.com/embed/` |
| `INVIDIOUS_INSTANCE` | The host of the [Invidious](https://invidious.io) server that plays YouTube videos for feeds with a rule for it. | `yewtu.be` |
| `MAINTENANCE_MODE`, `MAINTENANCE_MESSAGE` | `1` answers everything except the four checks above with the message. | `0` |
| `LOG_LEVEL`, `LOG_FILE` | `debug`, `info`, `warning` or `error`, and `stderr` or `stdout`. | `info`, `stderr` |

[Differences from Miniflux](docs/differences.md) lists what does not work as in the original.

## License

[Apache 2.0](LICENSE), the license of Miniflux. Files translated from Miniflux, which is copyright The Miniflux
Authors, say so at the top. Files that follow the standard library of Go or its `golang.org/x` modules carry its
notice, and its [BSD license](LICENSES/BSD-3-Clause.txt) is here as well. The same goes for files that follow
[lib/pq](https://github.com/lib/pq), the PostgreSQL client of Miniflux, and its [MIT license](LICENSES/MIT.txt),
and for files that follow [cascadia](https://github.com/andybalholm/cascadia), which handles the CSS selectors of
Miniflux, and its [BSD license](LICENSES/BSD-2-Clause.txt), and [goquery](https://github.com/PuerkitoBio/goquery),
with which Miniflux changes HTML, and its [BSD license](LICENSES/BSD-3-Clause-goquery.txt).
