# Scope

- Mirror all of Miniflux, in this order:
  1. Fetching and parsing feeds, and cleaning their HTML
  2. Postgres and the REST API
  3. Refreshing feeds in the background
  4. Damaged input, load and lost connections
  5. The web interface, and logging in with a session
  6. The Fever and Google Reader APIs
  7. Integrations with other services
  8. OAuth and passkeys

  Why: the first parts try the most of Blood with the least code, and the later ones build on them.

- A part is done when it has been compared with Miniflux.

  Why: a difference is easier to explain while the code is fresh.
