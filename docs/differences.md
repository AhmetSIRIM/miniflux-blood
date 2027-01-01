# Differences from Miniflux

What this program does differently from Miniflux in the parts that it covers, and why.

| Difference | Why | Blood issue |
| --- | --- | --- |
| Feeds on servers that only speak TLS 1.2 cannot be read. | The TLS client of Blood only speaks TLS 1.3. | [#177](https://github.com/anomalyco/blood/issues/177) |
| `SSL_CERT_FILE` and `SSL_CERT_DIR` are ignored. | Blood reads the certificates of the system only. | [#13553](https://github.com/anomalyco/blood/issues/13553) |
| IPv6 addresses with a zone, such as `fe80::1%25eth0`, are refused. Links in a feed that is at such an address, or that names one as its site, stay relative or are left out. In the content of an entry, addresses with a zone keep their tracking parameters. If the entry itself is at one, all addresses do, and those that need it are left out, except for a `#fragment` in an `<a>`. The address of such an entry stays as the feed writes it. | They only have a meaning inside one machine, so no feed needs them. | |
| Spaces, the characters ``"<>[]\^`{\|}`` and those outside of ASCII, and a `%` that starts no escape, are escaped in the query of a request and in the `Referer` header, and `[` and `]` also in the path. | The HTTP client of Blood refuses them. Go sends them as they are. | |
| If the `Location` header of a redirect is no UTF-8, all its bytes outside of ASCII are escaped. Miniflux only does so in the path and the fragment, and refuses such a name of a user. | A `str` of Blood only holds UTF-8. | |
| The content of a redirect is not read. Miniflux reads its first 2 KiB, so it waits if they come slowly. | They have no use. | |
| The `Host` header has the name of the server in its standard form, which is in lower case, and the port without leading zeros. For `BÜCHER.example` that is `xn--bcher-kva.example`. Miniflux sends `xn--BCHER-2pa.example`, and `EXAMPLE.com` as it is. A name that has no standard form, such as `é-.example`, is refused. | The program brings the name into its form once, for both uses. | |
| Addresses such as `http://127.1/` or `http://2130706433/` are refused. | The HTTP client of Blood only knows IPv4 addresses with four numbers. | |
| A connection can take the whole 20 seconds that a feed has. Miniflux gives up after 10 if the server does not answer at all. | The HTTP client of Blood has one limit for the connection and the TLS handshake together, and Miniflux has none for the handshake. | |
| Some answers that break the rules of HTTP are refused, such as header lines without a carriage return. | The HTTP client of Blood is stricter than that of Go. | |
| Answers with very many or very large headers are refused, for example with 1500 header lines. | The HTTP client of Blood has lower limits. | |
| A gzip document can be followed by bytes with the value zero, but must not have a reserved flag in its header. | The gzip reader of Blood is more tolerant than that of Go in one case, and stricter in the other. | |
| A packed document can have at most 15 MiB and 64 KiB. Miniflux only limits the size after it is unpacked, which is 15 MiB in both programs. | No useful document gets that much larger by packing, and the limit saves memory. | |
| No feed can be read on a system without time zone files. | Without them, some dates would silently be wrong. | |
| A server that has both public and private addresses is refused. Miniflux connects to the public ones. | The HTTP client of Blood refuses a name if one of its addresses is private. It also tries IPv4 before IPv6, and Go does the opposite. | |
| More networks count as private. Miniflux allows `192.88.99.0/24`, `2001:10::/28`, `2001:20::/28` and public IPv4 addresses inside of `::ffff:0:0/96`, `64:ff9b::/96`, `64:ff9b:1::/48` and `2002::/16`. | The HTTP client of Blood has its own list. | |
| Proxies are not used, not even those in `HTTP_PROXY` and `HTTPS_PROXY`. | Not written yet. | |
| A date more than 292 billion years in the past keeps its sign. | It overflows in Go. | |
| If the content of an entry is no UTF-8, each broken byte becomes a replacement character before the content is cleaned. Miniflux cleans the bytes, so those on both sides of a tag that it removes can become one character, and they are escaped as they are in addresses. | A `str` of Blood only holds UTF-8. | |
| The content of an entry and of a feed has a limit on its size and on the number of its elements. An entry that goes beyond has no content, with a warning, and later ones of the same feed may have none either. Very long addresses are left out too. | Our own limits, like the one for documents. | |
| The rules that rewrite the content of some sites, and the one that adds a link to PDF files, are not applied. The reading time of an entry is only the duration that the feed gives, and is not estimated from the content. | Not written yet. | |
| `YOUTUBE_EMBED_URL_OVERRIDE` and `INVIDIOUS_INSTANCE` are ignored. | Not written yet. | |
| The program names itself in the `User-Agent` header. | It is not Miniflux. | |
