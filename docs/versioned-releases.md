# Versioned build releases

Build releases version the reusable workflows, composite actions, Taskfiles and
shared scripts together. This is separate from releasing a downstream provider or
CLI binary. The existing downstream release behavior is unchanged.

## Version policy

Use exact stable SemVer tags such as `v1.0.0`. Do not publish moving `v1`, `latest`
or `main` aliases as release versions. Keep tags and published releases immutable.
A commit pin is still required for remote GitHub Actions references:

```yaml
uses: openmcp-project/build/.github/workflows/ci.lib.yaml@<full-commit-sha> # v1.0.0
```

Replace the placeholder with the commit of the selected release tag, not the
object SHA of an annotated tag. `git rev-parse 'v1.0.0^{commit}'` resolves it.
Versioning removes the untagged-commit finding; retaining the full SHA avoids
introducing an unpinned-reference finding. It does not resolve secret inheritance
or permission findings.

Version the complete shared contract:

- **Patch:** compatible fixes, including compatible workflow/security fixes.
- **Minor:** new optional inputs, tasks or capabilities, without changing existing
  callers' behavior or requirements.
- **Major:** incompatible inputs, task behavior, defaults, supported tool versions,
  required secrets/permissions, or artifact/signing contracts.

Use `v1.0.0` as the proposed first baseline only after reviewing that contract.
This change does not create that tag. Prereleases are not part of this first
rollout; the validation tool deliberately accepts stable versions only.

## Maintainer release checklist

1. Merge and review the intended changes. Verify the selected commit's checks,
   including Build Version Tests and REUSE, are successful.
2. Protect release tags against changes and deletion in GitHub rulesets. Limit
   who can create release tags. Enable GitHub immutable releases where available.
   These protections must be configured separately; the workflow does not change
   repository settings. A mutable tag could otherwise redirect Renovate to a
   different commit under an already reviewed version.
3. Choose an unused, appropriately incremented version and a full commit SHA on
   `main`. Fetch `main` and the existing tags, then create the exact tag explicitly:

   ```sh
   git fetch origin main --tags
   VERSION=v1.0.0
   SHA=$(git rev-parse origin/main)
   # Review SHA and successful checks before continuing.
   git tag -a "$VERSION" "$SHA" -m "Build $VERSION"
   git push origin "refs/tags/$VERSION"
   ```

   Use your organization's tag-signing policy. Never force-update a release tag.
   Tags are visible to Renovate as soon as they are pushed, even before the
   release notes are published: the draft is not a distribution approval gate.
4. Run **Build Draft Release** on `main`, passing the existing tag:

   ```sh
   gh workflow run build-release.yaml --repo openmcp-project/build \
     --ref main -f version="$VERSION"
   ```

   The workflow verifies that the stable tag resolves to a commit on `main`,
   runs the helper tests, and creates a draft with generated release notes. It
   uses `GITHUB_TOKEN`; no App private key or inherited secrets are needed.
   `--verify-tag` prevents creating a missing tag. Existing releases are not
   overwritten: a duplicate creation fails and must be inspected manually.
5. Review the draft notes, especially compatibility and required permissions,
   then publish the draft explicitly in GitHub. No downstream binary releases
   or deployments are triggered by this workflow itself.

The validator is intentionally read-only. To inspect a tag locally:

```sh
go -C tools/build-release run . release-plan --repo ../.. v1.0.0
```

It checks tag existence, exact stable version syntax, commit resolution (including
annotated tags), and ancestry on `origin/main`. It does not itself verify CI
results, tag protection, signature validity, or approval: those are maintainer
checklist requirements.

## Opt-in consumer migration

Do not change all consumers before the first release exists. Start with one pilot
repository, preserve its existing custom Renovate rules and secret handling, and
validate generation and CI before rolling out further. Secret inheritance cleanup
is a separate change.

All remote `openmcp-project/build/...` references and the `hack/common` gitlink
must use the same release commit. Local composite action references under
`./hack/common` are versioned through that gitlink too.

1. Select an existing release and initialize the submodule:

   ```sh
   git submodule update --init --recursive
   VERSION=v1.0.0
   git -C hack/common fetch origin "refs/tags/$VERSION:refs/tags/$VERSION"
   git -C hack/common checkout --detach "$VERSION"
   SHA=$(git -C hack/common rev-parse "$VERSION^{commit}")
   git submodule set-branch --branch "$VERSION" hack/common
   ```

2. Update every remote build workflow/action reference to `@$SHA # $VERSION`.
   Keep the SHA complete, and the comment an exact version. For example:

   ```yaml
   uses: openmcp-project/build/.github/workflows/renovate-generate.lib.yaml@<full-commit-sha> # v1.0.0
   ```

3. Replace the shared preset in the consumer's `extends` list with the versioned
   build preset, leaving other presets, `ignorePresets`, custom managers and rules
   intact:

   ```json
   {
     "extends": [
       "github>openmcp-project/build:renovate-config#v1.0.0"
     ]
   }
   ```

   This preset extends the existing organization preset. It keeps build updates
   grouped and disables their automerge for explicit review, pins workflow SHAs,
   and uses SemVer for the build submodule. After each upgrade, update the preset's
   `#vX.Y.Z` suffix to the chosen release as well; grouping alone does not update
   a preset reference automatically.
4. Stage the version metadata, workflows and gitlink, then check alignment:

   ```sh
   git add .gitmodules .github/workflows hack/common
   go -C hack/common/tools/build-release run . check-caller --repo "$PWD"
   ```

   The checker compares the working `.gitmodules` version, local release tag,
   staged gitlink, checked-out submodule commit, and one-line remote build
   workflow/action references. Version metadata and workflow changes must be
   staged, and the submodule working tree must be clean. Folded/aliased remote
   references are not supported by this first checker; use one-line `uses`.
   It does not edit files, stage changes, fetch, commit, or publish.
5. Run Renovate against the pilot to verify that its next build update changes
   `.gitmodules`, the gitlink and all workflow pins together. Review generated
   changes; run the checker and the consumer checks before merging.

### Why `.gitmodules` uses a tag in its `branch` field

Renovate's native `git-submodules` manager supports exact version tags in the
`branch` field and updates both that value and the gitlink. A version comment on
workflow SHAs makes the native `github-actions` manager track releases rather
than main digests. The preset groups these updates; it is not an atomicity check,
so validate the resulting PR with the alignment checker.

```ini
[submodule "hack/common"]
    path = hack/common
    url = https://github.com/openmcp-project/build.git
    branch = v1.0.0
```

**Native Git caveat:** `git submodule update --remote` expects a remote branch and
will fail for a tag in this field. Use `git submodule update --init --recursive`
for the pinned checkout. For a manual upgrade, use the explicit fetch/checkout
procedure above. Do not return the field to `main`, which resumes unversioned
submodule updates.

## Validation and follow-up work

The Go helper has no external dependencies and lives in its own module, avoiding
a root `go.mod` in the shared scripts repository:

```sh
go -C tools/build-release test -race ./...
go -C tools/build-release vet ./...
```

Follow-ups, separate from introducing versioned build releases:

- Audit and harden the build workflows' secrets, permissions and Git operations.
- Remove `secrets: inherit` from consumers after verifying the explicit secret
  contract and environment-secret behavior in public and private test callers.
- Evaluate versioning reusable `.github` components separately. Do not freeze the
  centrally required `pr-gate`/Zizmor workflows without a rollout decision.
- Evaluate a Go tool for downstream binary release orchestration, including
  dry-run, retries/idempotency, assets and signed version commits. Assess existing
  tooling and reusable ideas from build PR #224; do not change release semantics
  as part of this initial versioning change.
