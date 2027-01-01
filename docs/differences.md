# Differences from Miniflux

What this program does differently from Miniflux in the parts that it covers, and why.

| Difference | Why | Blood issue |
| --- | --- | --- |
| Feeds on servers that only speak TLS 1.2 cannot be read. | The TLS client of Blood only speaks TLS 1.3. | [#177](https://github.com/anomalyco/blood/issues/177) |
| `SSL_CERT_FILE` and `SSL_CERT_DIR` are ignored. | Blood reads the certificates of the system only. | [#13553](https://github.com/anomalyco/blood/issues/13553) |
| Encodings that use several bytes for a character, such as GBK or Shift_JIS, are refused. | Not written yet. | |
| IPv6 addresses with a zone, such as `fe80::1%25eth0`, are refused. Links in a feed that is at such an address stay relative or are left out. | They only have a meaning inside one machine, so no feed needs them. | |
| Spaces, the characters ``"<>[]\^`{\|}`` and those outside of ASCII are escaped in the query of a request and in the `Referer` header. | The HTTP client of Blood refuses them. Go sends them as they are. | |
| The `Host` header has the name in lower case and the port without leading zeros. | The HTTP client of Blood writes it in that form. | |
| Addresses such as `http://127.1/` or `http://2130706433/` are refused. | The HTTP client of Blood only knows IPv4 addresses with four numbers. | |
| A connection can take the whole 20 seconds that a feed has. Miniflux gives up after 10 if the server does not answer at all. | The HTTP client of Blood has one limit for the connection and the TLS handshake together, and Miniflux has none for the handshake. | |
| Some answers that break the rules of HTTP are refused, such as header lines without a carriage return. | The HTTP client of Blood is stricter than that of Go. | |
| Answers with very many or very large headers are refused, for example with 1500 header lines. | The HTTP client of Blood has lower limits. | |
| A gzip document can have zero bytes behind it, but not a reserved flag in its header. | The gzip reader of Blood is more tolerant than that of Go in one case, and stricter in the other. | |
| A server can send 64 KiB more than the 15 MiB that a document can have. Miniflux only limits the document after it is unpacked. | No useful document gets that much larger by packing, and the limit saves memory. | |
| No feed can be read on a system without time zone files. | Without them, some dates would silently be wrong. | |
| Another list of private networks is refused. Miniflux also refuses `168.63.129.16`, `3fff::/20` and `5f00::/16`, and it allows `192.88.99.0/24`, `2001:10::/28`, `2001:20::/28` and public IPv4 addresses inside of `::ffff:0:0/96`, `64:ff9b::/96`, `64:ff9b:1::/48` and `2002::/16`. | The HTTP client of Blood has its own list. The list of Miniflux is planned. | |
| Proxies are not used, not even those in `HTTP_PROXY` and `HTTPS_PROXY`. | Not written yet. | |
| A date more than 292 billion years in the past keeps its sign. | It overflows in Go. | |
| The program names itself in the `User-Agent` header. | It is not Miniflux. | |
