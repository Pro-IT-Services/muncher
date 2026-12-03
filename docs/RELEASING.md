# Releasing

A release is made by pushing a version tag on a commit that is already on `main`:

```sh
git tag v0.4.0 && git push origin v0.4.0
```

The Release workflow (`.github/workflows/release.yml`) builds the installers, the plain binaries
and the container image, and publishes them. It refuses a tag whose commit is not on `main`.

## Repository and organization settings

The workflows cannot protect themselves: a pull request can change any workflow file. These
settings, made on GitHub, are what keep untrusted code away from the release keys and the
self-hosted runners.

- **Environment `release`** (Settings → Environments): add required reviewers, limit its
  deployment branches and tags to `v*`, and keep the `THEMOVIEDB` and `FANART` secrets there,
  not as repository secrets. The Release workflow's `release` job runs in this environment.
- **Tag protection** (Settings → Rules → Rulesets): only maintainers may create `v*` tags.
- **Branch protection on `main`**: pull requests with review; no direct pushes by others.
- **Self-hosted runners** (organization Settings → Actions → Runner groups): put the runners in
  a group that only this repository may use, limited to selected workflows
  (`ci.yml` and `release.yml` on `refs/heads/main` and `refs/tags/v*`). Pull requests run on
  GitHub's own runners.
- **Fork pull requests** (Settings → Actions → General): require approval for all outside
  contributors before workflows run.
