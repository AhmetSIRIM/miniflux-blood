# Mirror

- Rebuild [Miniflux](https://github.com/miniflux/v2/tree/2.3.7) in Blood and compare the two servers: send both the
  same requests and feeds. Fix every difference, or write down in `docs/differences.md` why it stays.

  Why: our goal is to try Blood on a real kind of server, not to design a product. A difference shows a mistake of
  ours or a gap in Blood.

- Stay on this version of Miniflux, even when a newer one is out. Keep everything else up to date.

  Why: if Miniflux changed too, we could not tell whether a difference comes from us or from its update.

- Keep the notices that the Apache 2.0 license of Miniflux asks for on everything taken over from it: its copyright
  and license lines stay at the top of the file, and a line below them says that we changed it.

  Why: the license allows copies and translations only with these notices.

- Keep the content of real feeds out of this repository, and write our own samples.

  Why: the license of Miniflux does not cover what other people publish in their feeds.
