# Blood

- Before writing Blood, read what it says itself, at the version in `package.blood`:
  - `skills/blood/SKILL.md` in https://github.com/anomalyco/blood, under the tag of that version. It is written
    for agents, and links to the rest.
  - `blood guide style` and the other topics in `blood guide list`. Run them in this repository, because elsewhere
    they may describe another version.

  Why: Blood is in early pre-alpha and may change with every release. Agents may not know it, and a copy of its
  advice in this repository would soon be wrong.

## Patches

- Work around a problem of Blood only while Blood still has it. First check Blood's latest `dev` branch, issues and
  pull requests, and open an issue if nobody has reported the problem. Once a Blood release has the fix, delete the
  workaround and its comments.

  Why: Blood changes fast, and a workaround that is no longer needed hides what Blood can do by now.

- Put this comment above every workaround, with a new number for each problem. If one problem needs changes in several
  places, repeat only the first line at the other places.

  ```
  // MINIFLUX-BLOOD-PATCH-1
  //
  // What this patch does: ...
  //
  // What this patch affects, side effects included: ...
  //
  // Remove this patch when Blood fixes: <full URL of the Blood issue or pull request>
  ```

  Why: after a Blood upgrade, a search for `MINIFLUX-BLOOD-PATCH` shows what can go.
