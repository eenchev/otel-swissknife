# Changelog files

Each pull request that a user can notice adds one file to this folder. Do not
change `CHANGELOG.md`: a release combines the files into it and removes them
([docs/RELEASING.md](../docs/RELEASING.md#release-notes)).

Give the file the name of your change, for example `cluster-refresh.md`:

```markdown
## app

### What changed for you

- `old_key` is now `new_key`. Change your config file.

### New

- The Cluster page has a **Refresh** button ([docs/cluster.md](docs/cluster.md)).

### Fixed

- A reload no longer closes the receivers.

## chart

### New

- `extraEnv` adds environment variables.
```

- Keep only the parts that you use. `What changed for you` tells what a person
  who upgrades must do or will see.
- Write each change as one list item.
- Write links as from the root of the repository, because the text moves into
  `CHANGELOG.md`.
- A pull request that a user cannot notice, such as a test or a refactor,
  needs no file.

To check the files, run `make changelog-check`. CI runs the same check.
