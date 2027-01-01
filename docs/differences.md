# Differences from Miniflux

What this program does differently from Miniflux in the parts that it covers, and why.

| Difference | Why | Blood issue |
| --- | --- | --- |
| Feeds on servers that only speak TLS 1.2 cannot be read. | The TLS client of Blood only speaks TLS 1.3. | [#177](https://github.com/anomalyco/blood/issues/177) |
| `SSL_CERT_FILE` and `SSL_CERT_DIR` are ignored. | Blood reads the certificates of the system only. | [#13553](https://github.com/anomalyco/blood/issues/13553) |
| Encodings that use several bytes for a character, such as GBK or Shift_JIS, are refused. | Not written yet. | |
| IPv6 addresses with a zone, such as `fe80::1%eth0`, are refused. | They only have a meaning inside one machine, so no feed needs them. | |
| The characters `"<>[]^`{\|}` and those outside of ASCII are escaped in the path and the query of a request. | The HTTP client of Blood refuses them. Go sends them as they are. | |
| Some answers that break the rules of HTTP are refused, such as header lines without a carriage return. | The HTTP client of Blood is stricter than that of Go. | |
| Zero bytes behind a gzip document do not matter. | The gzip reader of Blood skips them. | |
| Another list of private networks is refused. Miniflux also refuses `168.63.129.16`, `3fff::/20` and `5f00::/16`, and it allows public IPv4 addresses inside of `64:ff9b::/96` and `2002::/16`. | The HTTP client of Blood has its own list. The list of Miniflux is planned. | |
| Proxies are not used, not even those in `HTTP_PROXY` and `HTTPS_PROXY`. | Not written yet. | |
| A date more than 292 billion years in the past keeps its sign. | It overflows in Go. | |
| The program names itself in the `User-Agent` header. | It is not Miniflux. | |
