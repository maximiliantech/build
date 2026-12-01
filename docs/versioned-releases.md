# Versioned build releases

A build version covers the shared workflows, actions, Taskfiles and scripts.
It does not change how downstream binaries are released.

Use exact stable tags such as `v1.0.0`: patch for compatible fixes, minor for
compatible additions, major for breaking changes. Keep remote workflow references
pinned to the full release commit SHA:

```yaml
uses: openmcp-project/build/.github/workflows/ci.lib.yaml@<full-commit-sha> # v1.0.0
```

## Create a release

Before the first release, protect tags against changes/deletion and restrict who
can create them. Enable immutable releases where available. Review the selected
commit on `main` and ensure its checks are green; the helper does not verify CI
results, signatures or approval.

Create an unused version explicitly (`v1.0.0` is the proposed first baseline):

```sh
git fetch origin main --tags
VERSION=v1.0.0
SHA=$(git rev-parse origin/main)
# Review SHA before continuing; follow the organization's tag-signing policy.
git tag -a "$VERSION" "$SHA" -m "Build $VERSION"
git push origin "refs/tags/$VERSION"
gh workflow run build-release.yaml --repo openmcp-project/build \
  --ref main -f version="$VERSION"
```

**Build Draft Release** validates the existing tag's syntax and ancestry on
`main`, then creates a draft with generated notes. Review and publish the draft
in GitHub. It never creates missing tags or overwrites existing releases.

Tags are visible to Renovate immediately after pushing; the draft is not an
approval gate. Never move an existing release tag.

## Upgrade a consumer

Start with one pilot after the first release exists. Use the same release commit
for `hack/common` and every remote `openmcp-project/build/...` reference:

```sh
git submodule update --init --recursive
VERSION=v1.0.0
git -C hack/common fetch origin "refs/tags/$VERSION:refs/tags/$VERSION"
git -C hack/common checkout --detach "$VERSION"
SHA=$(git -C hack/common rev-parse "$VERSION^{commit}")
git submodule set-branch --branch "$VERSION" hack/common
```

Update the workflow references to `@$SHA # $VERSION` (the **commit** SHA, not an
annotated tag's object SHA). Local actions under `./hack/common` follow the gitlink.

Replace the organization preset in the consumer's `extends` list with:

```json
"github>openmcp-project/build:renovate-config#v1.0.0"
```

Keep its other presets and custom rules. The build preset extends the organization
preset, groups workflow/submodule updates and disables their automerge for review.
Update the preset's version suffix when upgrading too; grouping does not update
that reference automatically.

Stage and check the changes:

```sh
git add .gitmodules .github/workflows hack/common
go -C hack/common/tools/build-release run . check-caller --repo "$PWD"
```

The read-only checker compares the tag, staged gitlink, clean submodule checkout
and one-line workflow/action references. It does not support folded/aliased refs.
Verify the pilot's next Renovate update keeps everything aligned before rolling
out to more repositories. Secret inheritance cleanup is a separate change.

**Git caveat:** Renovate supports a version tag in `.gitmodules`' `branch` field,
but `git submodule update --remote` does not. Use `--init --recursive` for normal
checkouts and the fetch/checkout commands above for manual upgrades.

## Local checks

The Go helper has no external dependencies:

```sh
go -C tools/build-release run . release-plan --repo ../.. v1.0.0
go -C tools/build-release test -race ./...
go -C tools/build-release vet ./...
```
