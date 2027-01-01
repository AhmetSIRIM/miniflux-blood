# Miniflux in Blood

An experimental rewrite of [Miniflux](https://github.com/miniflux/v2), a feed reader server, in
[Blood](https://github.com/anomalyco/blood). It has no official connection to the Miniflux project. If you want to read
feeds, use the original.

The reference is [Miniflux 2.3.7](https://github.com/miniflux/v2/tree/2.3.7). So far it reads one feed in RSS, Atom
or JSON Feed:

```sh
blood pkg fetch
blood build -o build/miniflux_blood
build/miniflux_blood https://example.org/feed.xml
```

It writes the feed as JSON. Like Miniflux, it refuses addresses in private networks unless
`FETCHER_ALLOW_PRIVATE_NETWORKS=1` is set.

[Differences from Miniflux](docs/differences.md) lists what does not work as in the original.

## License

[Apache 2.0](LICENSE), the license of Miniflux. Files translated from Miniflux, which is copyright The Miniflux
Authors, say so at the top. Files that follow the standard library of Go or its `golang.org/x` modules carry its
notice, and its [BSD license](LICENSES/BSD-3-Clause.txt) is here as well. The same goes for files that follow
[lib/pq](https://github.com/lib/pq), the PostgreSQL client of Miniflux, and its [MIT license](LICENSES/MIT.txt).
