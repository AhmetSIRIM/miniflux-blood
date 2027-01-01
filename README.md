# Miniflux in Blood

An experimental rewrite of [Miniflux](https://github.com/miniflux/v2), a feed reader server, in
[Blood](https://github.com/anomalyco/blood). It has no official connection to the Miniflux project. If you want to read
feeds, use the original.

The reference is [Miniflux 2.3.7](https://github.com/miniflux/v2/tree/2.3.7). So far it reads one RSS feed:

```sh
blood pkg fetch
blood build -o build/miniflux_blood
build/miniflux_blood https://example.org/feed.xml
```

It writes the feed as JSON. Like Miniflux, it refuses addresses in private networks unless
`FETCHER_ALLOW_PRIVATE_NETWORKS=1` is set.

Known differences from Miniflux:

- Servers that only speak TLS 1.2 cannot be reached, because [the TLS client of Blood speaks
  1.3](https://github.com/anomalyco/blood/issues/177).
- Documents are asked for with gzip compression only, not Brotli.
- Encodings that use several bytes for a character, such as GBK or Shift_JIS, are refused.
- Addresses of IPv6 hosts with a zone are refused.

## License

[Apache 2.0](LICENSE), the license of Miniflux. Files translated from Miniflux, which is copyright The Miniflux
Authors, say so at the top. So do files that follow the standard library of Go, which has the [BSD
license](LICENSES/BSD-3-Clause.txt).
