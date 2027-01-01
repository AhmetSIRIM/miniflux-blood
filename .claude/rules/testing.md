# Testing

- See a new test fail on purposely broken code before relying on it.

  Why: a test that cannot fail proves nothing.

- Never delete, skip or loosen a failing test to get a green run.

  Why: a red test shows a mistake, and a deleted one hides it.

- Take limits from official documentation where it has one. Otherwise set our own, and say that it is ours.

  Why: a documented limit is easier to trust than one we made up, and readers can tell the two apart.
