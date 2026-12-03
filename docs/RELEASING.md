# Releasing

1. In `CHANGELOG.md`, rename `## Unreleased` to the version and date, e.g.
   `## v0.5.0 (2026-12-10)`, and start a new empty `## Unreleased` above it. Write for people
   who run Muncher: what is new, what changed for them, what to do when upgrading. Wrapped
   lines are fine; the notes are unwrapped for GitHub.
2. Commit and push that to `main`.
3. Tag the commit and push the tag:

   ```sh
   git tag v0.5.0 && git push origin v0.5.0
   ```

4. Approve the run in Actions: the `release` job waits for a reviewer of the `release`
   environment.

The Release workflow (`.github/workflows/release.yml`) builds the installers, the plain binaries
and the container image, and publishes them with the version's `CHANGELOG.md` section as the
release notes (`scripts/release-notes.py`). It refuses a tag whose commit is not on `main`, and
a tag without its section in `CHANGELOG.md`.

## Repository and organization settings

The workflows cannot protect themselves: a pull request can change any workflow file. These
settings, made on GitHub, are what keep untrusted code away from the release keys and the
self-hosted runners.

- **Environment `release`** (Settings → Environments): add required reviewers, limit its
  deployment branches and tags to `v*`, and keep the `THEMOVIEDB` and `FANART` secrets there,
  not as repository secrets. The Release workflow's `release` job runs in this environment.
- **Tag protection** (Settings → Rules → Rulesets): only maintainers may create `v*` tags.
- **Branch protection on `main`**: pull requests with review; no direct pushes by others.
- **Self-hosted runners** (organization Settings → Actions → Runner groups): the runners are in
  the group "Trusted builds", which only this repository and M365-smtp-relay may use; the
  Default group allows no public repositories. The group is not limited to selected workflows:
  that list needs exact refs, and release tags (`refs/tags/v*`) cannot be listed by pattern.
  Pull requests run on GitHub's own runners, and fork pull requests need approval.
- **Fork pull requests** (Settings → Actions → General): require approval for all outside
  contributors before workflows run.
