// SPDX-FileCopyrightText: 2026 SAP SE or an SAP affiliate company
// SPDX-License-Identifier: Apache-2.0

// build-release performs read-only checks for build tags and consumer alignment.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	stableVersion = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	commitSHA     = regexp.MustCompile(`^[0-9a-f]{40}$`)
	buildUse      = regexp.MustCompile(`^\s*uses:\s*["']?openmcp-project/build/[^@\s"']+@([^\s"'#]+)["']?\s*(?:#\s*(v[0-9]+\.[0-9]+\.[0-9]+)(?:\s|$))?`)
)

type plan struct {
	Version           string `json:"version"`
	SHA               string `json:"sha"`
	CheckedReferences int    `json:"checked_references,omitempty"`
}

func git(repo string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	// No command here requires network authentication or interactive input.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s failed: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

func tagCommit(repo, version string) (string, error) {
	if !stableVersion.MatchString(version) {
		return "", fmt.Errorf("expected an exact stable version such as v1.0.0, got %q", version)
	}
	sha, err := git(repo, "rev-parse", "--verify", "refs/tags/"+version+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("cannot resolve release tag %s: %w", version, err)
	}
	if !commitSHA.MatchString(sha) {
		return "", errors.New("expected a full GitHub commit SHA")
	}
	return sha, nil
}

func releasePlan(repo, version, mainRef string) (plan, error) {
	sha, err := tagCommit(repo, version)
	if err != nil {
		return plan{}, err
	}
	mainSHA, err := git(repo, "rev-parse", "--verify", "--end-of-options", mainRef+"^{commit}")
	if err != nil || !commitSHA.MatchString(mainSHA) {
		return plan{}, fmt.Errorf("cannot resolve main ref %q to a full commit SHA", mainRef)
	}
	if _, err = git(repo, "merge-base", "--is-ancestor", sha, mainSHA); err != nil {
		return plan{}, fmt.Errorf("release tag %s must point to a commit on %s: %w", version, mainRef, err)
	}
	return plan{Version: version, SHA: sha}, nil
}

func checkCaller(repo string) (plan, error) {
	entries, err := git(repo, "config", "--file", ".gitmodules", "--get-regexp", `^submodule\..*\.path$`)
	if err != nil {
		return plan{}, err
	}
	var names []string
	for line := range strings.SplitSeq(entries, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == "hack/common" {
			names = append(names, strings.TrimSuffix(strings.TrimPrefix(fields[0], "submodule."), ".path"))
		}
	}
	if len(names) != 1 {
		return plan{}, errors.New("expected exactly one hack/common submodule")
	}
	version, err := git(repo, "config", "--file", ".gitmodules", "--get", "submodule."+names[0]+".branch")
	if err != nil {
		return plan{}, err
	}
	sha, err := tagCommit(filepath.Join(repo, "hack/common"), version)
	if err != nil {
		return plan{}, err
	}
	entry, err := git(repo, "ls-files", "--stage", "--", "hack/common")
	if err != nil {
		return plan{}, err
	}
	fields := strings.Fields(entry)
	if len(fields) != 4 || fields[0] != "160000" || fields[1] != sha || fields[2] != "0" {
		return plan{}, fmt.Errorf("staged hack/common gitlink must match %s (%s)", version, sha)
	}
	head, err := git(filepath.Join(repo, "hack/common"), "rev-parse", "HEAD")
	if err != nil {
		return plan{}, err
	}
	if head != sha {
		return plan{}, fmt.Errorf("hack/common checkout must match %s (%s)", version, sha)
	}
	status, err := git(filepath.Join(repo, "hack/common"), "status", "--porcelain")
	if err != nil {
		return plan{}, err
	}
	if status != "" {
		return plan{}, errors.New("hack/common must have a clean working tree")
	}
	if _, err = git(repo, "ls-files", "--error-unmatch", "--", ".gitmodules"); err != nil {
		return plan{}, errors.New("stage .gitmodules before checking alignment")
	}
	if _, err = git(repo, "diff", "--quiet", "--", ".gitmodules", ".github/workflows"); err != nil {
		return plan{}, errors.New("stage .gitmodules and workflow changes before checking alignment")
	}
	paths, err := filepath.Glob(filepath.Join(repo, ".github/workflows", "*"))
	if err != nil {
		return plan{}, err
	}
	checked := 0
	for _, path := range paths {
		ext := filepath.Ext(path)
		if ext != ".yml" && ext != ".yaml" {
			continue
		}
		relative, err := filepath.Rel(repo, path)
		if err != nil {
			return plan{}, err
		}
		if _, err = git(repo, "ls-files", "--error-unmatch", "--", relative); err != nil {
			return plan{}, fmt.Errorf("stage %s before checking alignment", relative)
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return plan{}, err
		}
		for lineNumber, line := range strings.Split(string(contents), "\n") {
			match := buildUse.FindStringSubmatch(line)
			if match == nil {
				if !strings.HasPrefix(strings.TrimSpace(line), "#") && strings.Contains(line, "openmcp-project/build/") {
					return plan{}, fmt.Errorf("%s:%d: use a one-line build reference for alignment checks", path, lineNumber+1)
				}
				continue
			}
			checked++
			if match[1] != sha || match[2] != version {
				return plan{}, fmt.Errorf("%s:%d must use @%s # %s", relative, lineNumber+1, sha, version)
			}
		}
	}
	if checked == 0 {
		return plan{}, errors.New("no remote build workflow/action references found")
	}
	return plan{Version: version, SHA: sha, CheckedReferences: checked}, nil
}

func run(args []string, output io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: build-release release-plan [--repo DIR] [--main-ref REF] VERSION | check-caller [--repo DIR]")
	}
	if args[0] != "release-plan" && args[0] != "check-caller" {
		return fmt.Errorf("unknown command %q", args[0])
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(output)
	repo := flags.String("repo", ".", "repository directory")
	var mainRef *string
	if args[0] == "release-plan" {
		mainRef = flags.String("main-ref", "origin/main", "main ref containing the release commit")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	var result plan
	var err error
	if args[0] == "release-plan" {
		if flags.NArg() != 1 {
			return errors.New("release-plan requires one exact version")
		}
		result, err = releasePlan(*repo, flags.Arg(0), *mainRef)
	} else {
		if flags.NArg() != 0 {
			return errors.New("check-caller does not accept positional arguments")
		}
		result, err = checkCaller(*repo)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(result)
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
