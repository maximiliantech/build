# Versioned build releases

A build version is an exact stable Git tag such as `v1.0.0`. It covers the shared
workflows, actions, Taskfiles and scripts. Downstream binary release behavior is
unchanged.

Remote workflow/action references remain pinned to the tag's full **commit** SHA
(not an annotated tag's object SHA), with the version in the comment:

```yaml
uses: openmcp-project/build/.github/workflows/ci.lib.yaml@<full-commit-sha> # v1.0.0
```

## GitHub release workflow

**Actions → Build Draft Release → Run workflow** accepts a `version` input and
runs only on `main`:

```sh
gh workflow run build-release.yaml --repo openmcp-project/build \
  --ref main -f version=v1.0.0
```

The workflow validates the version format, verifies that the existing tag resolves
to a commit on `origin/main`, and creates a GitHub draft with generated release notes.
It uses `GITHUB_TOKEN` with `contents: write`; no App private key is required.

The tag must already exist. The workflow does not select the next version, create
or move tags, overwrite existing releases, or publish the draft. Publication is a
separate action in **GitHub → Releases**. Tags are visible to Renovate independently
of whether the release is still a draft.

Tag protection, approval, successful commit checks and signature verification are
not enforced by this workflow. Stable release tags are expected to be immutable;
prereleases and moving version aliases are not accepted.

## Consumer references and Renovate

`hack/common` and all remote build references use the same release commit. Local
actions under `./hack/common` follow the submodule's gitlink. Renovate tracks the
submodule's version through `.gitmodules`:

```ini
[submodule "hack/common"]
    path = hack/common
    url = https://github.com/openmcp-project/build.git
    branch = v1.0.0
```

The optional preset is referenced in the consumer's `extends` list:

```json
"github>openmcp-project/build:renovate-config#v1.0.0"
```

It extends the organization preset, groups build workflow/submodule updates,
pins workflow SHAs and disables build automerge. It does not automatically update
its own version suffix or enforce alignment. Review that the gitlink, workflow
SHAs and version comments agree before merging an update.

**Git limitation:** a tag in the `branch` field is supported by Renovate, but not
by `git submodule update --remote`. Normal pinned checkouts use
`git submodule update --init --recursive`.
