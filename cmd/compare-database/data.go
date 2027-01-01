package main

import "strings"

// change is what to do to a database once it has a version.
type change struct {
	version int
	change  string
}

// oldZones are names of time zones that Miniflux replaces, and some that look like them.
var oldZones = strings.Fields(`
	Africa/Asmera America/Argentina/ComodRivadavia America/Buenos_Aires America/Catamarca America/Cordoba America/Jujuy
	America/Mendoza America/Rosario America/Fort_Wayne America/Indianapolis America/Knox_IN America/Louisville
	America/Godthab Antarctica/South_Pole Asia/Ashkhabad Asia/Calcutta Asia/Choibalsan Asia/Chungking Asia/Dacca
	Asia/Katmandu Asia/Macao Asia/Rangoon Asia/Saigon Asia/Thimbu Asia/Ujung_Pandang Asia/Ulan_Bator Atlantic/Faeroe
	Australia/ACT Australia/LHI Australia/North Australia/NSW Australia/Queensland Australia/South Australia/Tasmania
	Australia/Victoria Australia/West Brazil/Acre Brazil/DeNoronha Brazil/East Brazil/West Canada/Atlantic
	Canada/Central Canada/Eastern Canada/Mountain Canada/Newfoundland Canada/Pacific Canada/Saskatchewan Canada/Yukon
	CET EET Europe/Kiev Europe/Uzhgorod Europe/Zaporozhye MET WET Chile/Continental Chile/EasterIsland CST6CDT EST
	EST5EDT HST MST MST7MDT PST8PDT Cuba Egypt Eire GB GB-Eire Hongkong Iceland Iran Israel Jamaica Japan Libya Poland
	Portugal PRC ROC ROK Singapore Turkey GMT+0 GMT-0 GMT0 Greenwich UCT Universal Zulu Mexico/BajaNorte
	Mexico/BajaSur Mexico/General Navajo US/Alaska US/Aleutian US/Arizona US/Central US/Eastern US/East-Indiana
	US/Hawaii US/Indiana-Starke US/Michigan US/Mountain US/Pacific US/Samoa Kwajalein NZ NZ-CHAT Pacific/Enderbury
	Pacific/Ponape Pacific/Truk Factory W-SU
	UTC utc us/pacific Europe/Berlin Mars/Olympus US/Pacific-New GMT+1 cet`)

// samples are data that later migrations change, in the version in which each can first
// be there.
var samples = []change{
	{1, `
		INSERT INTO users (username, timezone) SELECT 'zone ' || name, name FROM unnest(string_to_array('` + strings.Join(oldZones, " ") + `', ' ')) name;
		INSERT INTO users (username, password, is_admin, language, timezone, theme) VALUES
			('empty', '', NULL, '', '', ''),
			('space', NULL, true, NULL, ' UTC', NULL),
			('tab', NULL, true, NULL, E'US/Pacific\t', 'default'),
			('sans', NULL, false, 'fr_FR', 'UTC', 'sansserif'),
			('black', NULL, false, 'fr_FR', 'UTC', 'black'),
			('Ümit "$1" \ ''; --', NULL, false, 'tr_TR', 'Türkiye', 'DEFAULT');
		INSERT INTO sessions (user_id, token, created_at, user_agent, ip) VALUES
			(1, 'a', NULL, NULL, NULL),
			(1, 'b', '2017-11-20 01:02:03.456789+00', 'Browser', '127.0.0.1'),
			(2, 'c', '0001-01-01 00:00:00+00', '', '::1'),
			(2, 'd', 'infinity', '', '::ffff:10.0.0.1/96');
		INSERT INTO categories (user_id, title) SELECT id, 'All' FROM users;
		INSERT INTO feeds (user_id, category_id, title, feed_url, site_url, checked_at, parsing_error_msg, parsing_error_count)
			SELECT user_id, id, 'Feed', 'https://example.org/' || id, '', CASE WHEN id % 2 = 0 THEN '2018-01-01 00:00:00+00'::timestamptz END, NULL, NULL FROM categories;
		INSERT INTO entries (user_id, feed_id, hash, published_at, title, url, author, content, status)
			SELECT 1, 1, 'hash ' || n, '2018-02-03 04:05:06.7+00'::timestamptz + n * interval '1 day', 'Title ' || n, 'https://example.org/' || n,
				CASE n % 3 WHEN 0 THEN NULL WHEN 1 THEN '' ELSE 'Ada' END,
				CASE n % 3 WHEN 0 THEN NULL WHEN 1 THEN '' ELSE '<p>The quick brown foxes ' || n || '</p>' END,
				(ARRAY['unread', 'read', 'removed', NULL])[n % 4 + 1]::entry_status
			FROM generate_series(1, 24) n;
		INSERT INTO entries (user_id, feed_id, hash, published_at, title, url, content, status) VALUES
			(1, 1, '', '2018-01-01 00:00:00+00', '', '', '', 'removed'),
			(1, 2, '', '2018-01-01 00:00:00+00', '', '', '', 'unread'),
			(1, 2, 'hash 1', '-infinity', 'The same hash in another feed', 'https://example.org/' || repeat('long', 1000), repeat('word ', 300000), 'removed'),
			(1, 2, 'Ö', '9999-12-31 00:00:00+00', E'line\nbreak\ttab', 'https://example.org/\\x', 'Ünïcode 漢字 𝄞', 'removed');
		INSERT INTO enclosures (user_id, entry_id, url, size, mime_type)
			SELECT 1, entry, url, size, NULL
			FROM generate_series(1, 3) entry, unnest(ARRAY['', 'a', 'A', 'é', 'https://example.org/' || repeat('long', 1000), 'back\\slash']) url, unnest(ARRAY[0, NULL, 2147483647]) size;
		INSERT INTO icons (hash, mime_type, content) SELECT 'icon ' || n, 'image/png', decode('00ff', 'hex') FROM generate_series(1, 30) n;
		INSERT INTO feed_icons (feed_id, icon_id) VALUES (1, 1), (2, 1), (3, 2);
		-- Rows without their feed, as a restored database can have them.
		SET session_replication_role = replica;
		INSERT INTO entries (user_id, feed_id, hash, published_at, title, url, status) VALUES
			(1, 7777, 'orphan', '2018-01-01 00:00:00+00', 'Orphan', '', 'removed'),
			(1, 7777, 'orphan 2', '2018-01-01 00:00:00+00', 'Orphan', '', 'read');`},
	// Old versions of Miniflux made this column here.
	{2, `
		CREATE EXTENSION hstore;
		ALTER TABLE users ADD COLUMN extra hstore;
		UPDATE users SET extra = '' WHERE id % 5 = 1;
		UPDATE users SET extra = hstore(ARRAY['custom_css', 'google_id', 'oidc_id'], ARRAY['a { b: "c" } /* $1 '' \ */', 'google ' || id, 'oidc ' || id]) WHERE id % 5 = 2;
		UPDATE users SET extra = hstore(ARRAY['custom_css', 'google_id', 'other'], ARRAY[NULL, '', 'x']) WHERE id % 5 = 3;
		UPDATE users SET extra = hstore(ARRAY['custom_css', 'CUSTOM_CSS'], ARRAY[E'two\nlines\tÜ 𝄞', 'x']) WHERE id % 5 = 4;`},
	{3, `INSERT INTO tokens (id, value) VALUES ('token', 'value');`},
	{4, `UPDATE users SET entry_direction = NULL WHERE id % 3 = 0;`},
	{5, `
		INSERT INTO integrations (user_id, fever_enabled, fever_username, fever_password, fever_token)
			SELECT n, n % 2 = 0, 'ada', 'password', (ARRAY['', NULL, 'ABCDEF0123', 'abcdef0123', 'ÄÖ İ', ' '])[n % 6 + 1] FROM generate_series(1, 12) n;
		INSERT INTO integrations (user_id, fever_token) VALUES (7777, 'nobody'), (-1, '');`},
	{9, `INSERT INTO user_sessions (user_id, token, ip) VALUES (3, 'e', '10.0.0.0/8');`},
	{10, `INSERT INTO sessions (id, data) VALUES ('session', '{"a": [1, null]}');`},
	{17, `UPDATE integrations SET pocket_enabled = NULL, pocket_access_token = 'token' WHERE user_id = 2;`},
	{18, `INSERT INTO user_sessions (user_id, token, ip, user_agent, created_at) VALUES (4, 'f', NULL, NULL, NULL);`},
	{27, `
		INSERT INTO api_keys (user_id, token, description, last_used_at, created_at) VALUES
			(1, '', 'empty', NULL, NULL), (1, 'Tökén \x41', 'letters', NULL, '2019-01-01 00:00:00+00'), (2, repeat('a', 10000), '', NULL, '2019-01-01 00:00:00+00');`},
	{28, `UPDATE entries SET share_code = 'code' WHERE id = 1;`},
	{46, `INSERT INTO acme_cache VALUES ('key', '\x00', '2020-01-01 00:00:00+00');`},
	{63, `UPDATE users SET double_tap = (ARRAY[true, false, NULL])[id % 3 + 1];`},
	{64, `
		UPDATE entries SET tags = (ARRAY['{}', '{""}', '{"",a,"",b}', '{NULL,""}', '{a,A," "}', NULL])[id % 6 + 1]::text[];`},
	{82, `
		INSERT INTO webauthn_credentials (handle, cred_id, user_id, public_key, attestation_type, name) VALUES
			('\x01', '\x01', 1, '\x', '', NULL), ('\x02', '\x02', 1, '\x00', 'none', ''), ('\x03', '\x03', 2, '\xff', 'none', 'Key');`},
	{106, `
		UPDATE icons SET external_id = NULL WHERE id % 5 = 0;
		UPDATE icons SET external_id = 'given ' || id WHERE id % 5 = 1;`},
	{135, `UPDATE integrations SET gotify_enabled = (ARRAY[true, false, NULL])[user_id % 3 + 1] WHERE user_id > 0;`},
}

// refusal is a database that Miniflux does not migrate to the end.
type refusal struct {
	name string
	// code is how Miniflux ends.
	code    int
	version int
	change  string
}

var refusals = []refusal{
	{"a user without a time zone", 1, 1, `UPDATE users SET timezone = NULL WHERE id = 5`},
	{"a session with an address that is none", 1, 1, `UPDATE sessions SET ip = 'nowhere' WHERE id = 1`},
	{"an enclosure with a broken escape", 1, 1, `UPDATE enclosures SET url = 'https://example.org/\q' WHERE id = 1`},
	{"two users with the same account", 1, 2, `UPDATE users SET extra = 'google_id=>same' WHERE id < 3`},
	{"a column that is no hstore", 1, 2, `ALTER TABLE users DROP COLUMN extra, ADD COLUMN extra text`},
	{"a column in another schema", 1, 2, `ALTER TABLE users DROP COLUMN extra; CREATE SCHEMA other; CREATE TABLE other.users (extra hstore)`},
	{"an index that is missing", 1, 40, `DROP INDEX enclosures_user_entry_url_idx`},
	{"a column that is already there", 1, 60, `ALTER TABLE feeds ADD COLUMN proxy_url text`},
	{"a table that is missing", 1, 100, `DROP TABLE enclosures`},
	{"no version", 1, 10, `DELETE FROM schema_version`},
	{"a version that is no number", 1, 10, `UPDATE schema_version SET version = 'ten'`},
	{"a version with a sign", 0, 10, `UPDATE schema_version SET version = '+10'`},
	{"a version with a space", 1, 10, `UPDATE schema_version SET version = ' 10'`},
	{"a version with an underscore", 1, 10, `UPDATE schema_version SET version = '1_0'`},
	{"a version that is too large", 1, 10, `UPDATE schema_version SET version = '99999999999999999999'`},
	{"a version of the future", 0, 10, `UPDATE schema_version SET version = '999'`},
	{"two versions", 0, 10, `INSERT INTO schema_version VALUES ('3')`},
}
