# Input

- Every feed is untrusted. Damaged input gets a clear error, never a crash, and every fetch has a limit on size and
  time.

  Why: feeds come from strangers, and many are broken.

- Follow Miniflux in refusing addresses inside private networks.

  Why: otherwise a feed address could reach servers that are not open to the internet.
