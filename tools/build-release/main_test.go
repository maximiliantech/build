// SPDX-FileCopyrightText: 2026 SAP SE or an SAP affiliate company
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	options := []string{"-C", repo, "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false", "-c", "user.name=Test", "-c", "user.email=test@example.com"}
	cmd := exec.CommandContext(ctx, "git", append(options, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (string, string) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "build")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	testGit(t, repo, "init", "-b", "main")
	write(t, filepath.Join(repo, "README.md"), "build\n")
	testGit(t, repo, "add", ".")
	testGit(t, repo, "commit", "-m", "initial")
	sha := testGit(t, repo, "rev-parse", "HEAD")
	testGit(t, repo, "tag", "v1.0.0")
	testGit(t, repo, "update-ref", "refs/remotes/origin/main", sha)
	return repo, sha
}

func callerFixture(t *testing.T) (string, string) {
	t.Helper()
	build, sha := fixture(t)
	repo := filepath.Join(t.TempDir(), "caller")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	testGit(t, repo, "init", "-b", "main")
	testGit(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", build, "hack/common")
	testGit(t, repo, "config", "--file", ".gitmodules", "submodule.hack/common.branch", "v1.0.0")
	write(t, filepath.Join(repo, ".github/workflows/ci.yaml"), workflow(sha, "v1.0.0"))
	testGit(t, repo, "add", ".")
	return repo, sha
}

func workflow(ref, version string) string {
	return "jobs:\n  ci:\n    uses: openmcp-project/build/.github/workflows/ci.lib.yaml@" + ref + " # " + version + "\n"
}

func TestExactStableVersions(t *testing.T) {
	for _, version := range []string{"v1.0.0", "v0.1.0", "v12.34.56"} {
		if !stableVersion.MatchString(version) {
			t.Errorf("valid version rejected: %s", version)
		}
	}
	for _, version := range []string{"main", "v1", "1.0.0", "v01.0.0", "v1.0.0-rc.1", "v1.0.0+build", "v1.0.0\n", "--help"} {
		if stableVersion.MatchString(version) {
			t.Errorf("invalid version accepted: %q", version)
		}
	}
}

func TestReleaseTags(t *testing.T) {
	repo, sha := fixture(t)
	testGit(t, repo, "tag", "-a", "v1.0.1", "-m", "release")
	for _, version := range []string{"v1.0.0", "v1.0.1"} {
		p, err := releasePlan(repo, version, "origin/main")
		if err != nil || p.SHA != sha || p.Version != version {
			t.Fatalf("tag must resolve to commit: %+v, %v", p, err)
		}
	}
}

func TestReleaseRejectsMissingTagOrMain(t *testing.T) {
	repo, _ := fixture(t)
	if _, err := releasePlan(repo, "v2.0.0", "origin/main"); err == nil {
		t.Fatal("missing tag accepted")
	}
	if _, err := releasePlan(repo, "v1.0.0", "missing-main"); err == nil {
		t.Fatal("missing main accepted")
	}
}

func TestReleaseRejectsCommitOutsideMain(t *testing.T) {
	repo, _ := fixture(t)
	testGit(t, repo, "checkout", "-b", "feature")
	write(t, filepath.Join(repo, "feature"), "unreviewed\n")
	testGit(t, repo, "add", ".")
	testGit(t, repo, "commit", "-m", "feature")
	testGit(t, repo, "tag", "v2.0.0")
	if _, err := releasePlan(repo, "v2.0.0", "origin/main"); err == nil {
		t.Fatal("tag outside main accepted")
	}
}

func TestReleaseRejectsNonCommitTag(t *testing.T) {
	repo, _ := fixture(t)
	blob := testGit(t, repo, "rev-parse", "HEAD:README.md")
	testGit(t, repo, "tag", "v2.0.0", blob)
	if _, err := releasePlan(repo, "v2.0.0", "origin/main"); err == nil {
		t.Fatal("blob tag accepted")
	}
}

func TestAlignedCaller(t *testing.T) {
	repo, sha := callerFixture(t)
	p, err := checkCaller(repo)
	if err != nil || p.SHA != sha || p.Version != "v1.0.0" || p.CheckedReferences != 1 {
		t.Fatalf("aligned caller rejected: %+v, %v", p, err)
	}
}

func TestCallerRejectsMainTracking(t *testing.T) {
	repo, _ := callerFixture(t)
	testGit(t, repo, "config", "--file", ".gitmodules", "submodule.hack/common.branch", "main")
	testGit(t, repo, "add", ".")
	if _, err := checkCaller(repo); err == nil {
		t.Fatal("main tracking accepted")
	}
}

func TestCallerRejectsMismatchedWorkflow(t *testing.T) {
	for _, test := range []struct{ name, ref, version string }{
		{"unpinned", "v1.0.0", "v1.0.0"},
		{"wrong-sha", strings.Repeat("0", 40), "v1.0.0"},
		{"wrong-version", "", "v2.0.0"},
		{"main-comment", "", "main"},
		{"prerelease-comment", "", "v1.0.0-rc.1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo, sha := callerFixture(t)
			ref := test.ref
			if ref == "" {
				ref = sha
			}
			write(t, filepath.Join(repo, ".github/workflows/ci.yaml"), workflow(ref, test.version))
			testGit(t, repo, "add", ".")
			if _, err := checkCaller(repo); err == nil {
				t.Fatal("mismatched workflow accepted")
			}
		})
	}
}

func TestCallerRejectsWrongGitlink(t *testing.T) {
	repo, _ := callerFixture(t)
	testGit(t, repo, "update-index", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+",hack/common")
	if _, err := checkCaller(repo); err == nil {
		t.Fatal("wrong gitlink accepted")
	}
}

func TestCallerRejectsWrongCheckout(t *testing.T) {
	repo, _ := callerFixture(t)
	submodule := filepath.Join(repo, "hack/common")
	write(t, filepath.Join(submodule, "change"), "new commit\n")
	testGit(t, submodule, "add", ".")
	testGit(t, submodule, "commit", "-m", "change")
	if _, err := checkCaller(repo); err == nil {
		t.Fatal("wrong submodule checkout accepted")
	}
}

func TestCallerChecksAllRemoteReferences(t *testing.T) {
	repo, sha := callerFixture(t)
	write(t, filepath.Join(repo, ".github/workflows/release.yml"), "jobs:\n  release:\n    uses: 'openmcp-project/build/.github/workflows/release.lib.yaml@"+sha+"' # v1.0.0\n")
	testGit(t, repo, "add", ".")
	p, err := checkCaller(repo)
	if err != nil || p.CheckedReferences != 2 {
		t.Fatalf("all references must be checked: %+v, %v", p, err)
	}
}

func TestCallerRejectsUnstagedChanges(t *testing.T) {
	repo, sha := callerFixture(t)
	write(t, filepath.Join(repo, ".github/workflows/ci.yaml"), workflow(sha, "v1.0.0")+"# unstaged\n")
	if _, err := checkCaller(repo); err == nil {
		t.Fatal("unstaged workflow accepted")
	}
}

func TestCallerRejectsUntrackedWorkflow(t *testing.T) {
	repo, sha := callerFixture(t)
	write(t, filepath.Join(repo, ".github/workflows/new.yml"), workflow(sha, "v1.0.0"))
	if _, err := checkCaller(repo); err == nil {
		t.Fatal("untracked workflow accepted")
	}
}

func TestCallerRejectsDirtySubmodule(t *testing.T) {
	repo, _ := callerFixture(t)
	write(t, filepath.Join(repo, "hack/common/README.md"), "local change\n")
	if _, err := checkCaller(repo); err == nil {
		t.Fatal("dirty submodule accepted")
	}
}

func TestCallerRejectsFoldedReference(t *testing.T) {
	repo, sha := callerFixture(t)
	write(t, filepath.Join(repo, ".github/workflows/release.yml"), "jobs:\n  release:\n    uses: >-\n      openmcp-project/build/.github/workflows/release.lib.yaml@"+sha+" # v1.0.0\n")
	testGit(t, repo, "add", ".")
	if _, err := checkCaller(repo); err == nil {
		t.Fatal("unsupported folded reference accepted")
	}
}

func TestCallerRejectsMissingReferences(t *testing.T) {
	repo, _ := callerFixture(t)
	write(t, filepath.Join(repo, ".github/workflows/ci.yaml"), "jobs: {}\n")
	testGit(t, repo, "add", ".")
	if _, err := checkCaller(repo); err == nil {
		t.Fatal("missing references accepted")
	}
}

func TestCLIDoesNotModifyRepository(t *testing.T) {
	repo, sha := fixture(t)
	before := testGit(t, repo, "status", "--porcelain")
	var out bytes.Buffer
	if err := run([]string{"release-plan", "--repo", repo, "v1.0.0"}, &out); err != nil {
		t.Fatal(err)
	}
	var result plan
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.SHA != sha {
		t.Fatalf("invalid JSON result: %s, %v", out.String(), err)
	}
	if testGit(t, repo, "status", "--porcelain") != before {
		t.Fatal("release plan modified repository")
	}
}

func TestCLIRejectsInvalidArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"publish"}, {"release-plan"}, {"check-caller", "unexpected"}, {"release-plan", "--bad"}} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("invalid arguments accepted: %v", args)
		}
	}
}
