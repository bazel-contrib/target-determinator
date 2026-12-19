package pkg

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bazel-contrib/target-determinator/common"
)

func Test_stringSliceContainsStartingWith(t *testing.T) {
	type args struct {
		slice   []common.RelPath
		element common.RelPath
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			"containsExact",
			args{
				[]common.RelPath{common.NewRelPath("foo")},
				common.NewRelPath("foo"),
			},
			true,
		},
		{
			"containsDirWithoutTrailingSlash",
			args{
				[]common.RelPath{common.NewRelPath("foo"), common.NewRelPath("bar/baz")},
				common.NewRelPath("foo/"),
			},
			true,
		},
		{
			"containsDirWithTrailingSlashButIsFile",
			args{
				[]common.RelPath{common.NewRelPath("foo/")},
				common.NewRelPath("foo"),
			},
			false,
		},
		{
			"containsPrefix",
			args{
				[]common.RelPath{common.NewRelPath("foo")},
				common.NewRelPath("foo/bar"),
			},
			true,
		},
		{
			"otherIsPrefix",
			args{
				[]common.RelPath{common.NewRelPath("foo/bar")},
				common.NewRelPath("foo"),
			},
			false,
		},
		{
			"doesNotContain",
			args{
				[]common.RelPath{common.NewRelPath("foo"), common.NewRelPath("bar/baz")},
				common.NewRelPath("frob"),
			},
			false,
		},
		{
			"stringPrefixButNotPathPrefix",
			args{
				[]common.RelPath{common.NewRelPath("foo/b")},
				common.NewRelPath("foo/bar"),
			},
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stringSliceContainsStartingWith(tt.args.slice, tt.args.element); got != tt.want {
				t.Errorf("stringSliceContainsStartingWith() with (slice = %v, element = %v) returns %v, want %v",
					tt.args.slice, tt.args.element.String(), got, tt.want)
			}
		})
	}
}

func Test_ParseCanonicalLabel(t *testing.T) {
	n := Normalizer{}
	for _, tt := range []string{
		"@//label",
		"@//label:package",
		"//label:package",
		":package",
		"@rules_python~0.21.0~pip~pip_boto3//:pkg",
	} {
		_, err := n.ParseCanonicalLabel(tt)
		if err != nil {
			t.Errorf("ParseCanonicalLabel() with (label=%s) produces error %s", tt, err)
		}
	}
}

type failingCompatibilityQuery struct {
	DefaultBazelCmd
	failOn int
	calls  int
}

func (cmd *failingCompatibilityQuery) Execute(config BazelCmdConfig, _ []string, command string, args ...string) (int, error) {
	if command == "info" && len(args) == 1 {
		switch args[0] {
		case "release":
			fmt.Fprintln(config.Stdout, "release 7.2.0")
			return 0, nil
		case "starlark-semantics":
			fmt.Fprintln(config.Stdout, "enable_bzlmod=false")
			return 0, nil
		}
	}
	return 1, fmt.Errorf("unexpected command %s %v", command, args)
}

func (cmd *failingCompatibilityQuery) Cquery(_ string, _ BazelCmdConfig, _ []string, _ ...string) (int, error) {
	cmd.calls++
	if cmd.calls == cmd.failOn {
		return 1, fmt.Errorf("no such target //:bar")
	}
	return 0, nil
}

func TestInitialCompatibilityQueryError(t *testing.T) {
	targets, err := ParseTargetsList("set(//:foo //:bar)")
	if err != nil {
		t.Fatal(err)
	}
	// Bazel 7.2 queries non-alias and alias targets separately before querying dependencies.
	for _, failOn := range []int{1, 2} {
		cmd := &failingCompatibilityQuery{failOn: failOn}
		results, err := doQueryDeps(&Context{BazelCmd: cmd, FilterIncompatibleTargets: true}, targets)
		if err == nil || !strings.Contains(err.Error(), "no such target //:bar") {
			t.Fatalf("query %d: unexpected error: %v", failOn, err)
		}
		if results == nil || results.QueryError != err || results.BazelRelease != "release 7.2.0" || results.MatchingTargets == nil || len(results.MatchingTargets.Labels()) != 0 || results.TargetHashCache == nil {
			t.Fatalf("query %d: expected an empty result with query error, got %+v", failOn, results)
		}
	}
}

func TestBeforeQueryFallbackRequiresSuccessfulCheckout(t *testing.T) {
	cmd := &failingCompatibilityQuery{failOn: 1}
	ctx := &Context{
		// The mock can query without a workspace, but restoring the checkout must fail.
		WorkspacePath:              filepath.Join(t.TempDir(), "missing"),
		BazelCmd:                   cmd,
		AnalysisCacheClearStrategy: "skip",
		BeforeQueryErrorBehavior:   "ignore-and-build-all",
		FilterIncompatibleTargets:  true,
	}
	_, _, err := FullyProcess(ctx, LabelledGitRev{Label: "before"}, LabelledGitRev{Label: "after"}, TargetsList{targets: "//:bar"})
	if err == nil || !strings.Contains(err.Error(), "no such target //:bar") || !strings.Contains(err.Error(), "failed to check out original commit") {
		t.Fatalf("expected both query and checkout errors, got %v", err)
	}
	if cmd.calls != 1 {
		t.Fatalf("expected no after query after checkout failed, got %d cqueries", cmd.calls)
	}
}

func TestBeforeQueryLeavesUninitializedSubmoduleUntouched(t *testing.T) {
	// Both repositories are local and only the file transport is needed.
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...)
		cmd.Dir = dir
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}

	root, dep := t.TempDir(), t.TempDir()
	git(dep, "init", "-q")
	git(root, "init", "-q")
	git(root, "config", "-f", ".gitmodules", "submodule.dep.path", "dep")
	git(root, "config", "-f", ".gitmodules", "submodule.dep.url", dep)
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("bazel-*\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(root, "add", ".gitmodules", ".gitignore")
	if err := os.Mkdir(filepath.Join(root, "dep"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"before", "after"} {
		git(dep, "commit", "--allow-empty", "-qm", state)
		git(root, "update-index", "--add", "--cacheinfo", "160000", git(dep, "rev-parse", "HEAD"), "dep")
		git(root, "commit", "-qm", state)
	}

	before, err := NewLabelledGitRev(root, "HEAD^", "before")
	if err != nil {
		t.Fatal(err)
	}
	ctx := &Context{WorkspacePath: root, CacheDirectory: t.TempDir(), EnforceCleanRepo: true}
	worktree, err := gitSafeCheckout(ctx, before, nil)
	if err != nil {
		t.Fatal(err)
	}
	if worktree == "" {
		t.Fatal("expected to initialize the submodule in a separate worktree")
	}
	if got, want := git(filepath.Join(worktree, "dep"), "rev-parse", "HEAD"), git(root, "rev-parse", before.GitRevision.Sha+":dep"); got != want {
		t.Fatalf("before submodule at %s, want %s", got, want)
	}
	if entries, err := os.ReadDir(filepath.Join(root, "dep")); err != nil || len(entries) != 0 {
		t.Fatalf("original submodule should remain empty, got %v, %v", entries, err)
	}

	// Reuse must tolerate Bazel's ignored output links, but never query
	// a tree containing a stale directory from another revision.
	if err := os.Symlink(t.TempDir(), filepath.Join(worktree, "bazel-bin")); err != nil {
		t.Fatal(err)
	}
	ctx.WorkspacePath = root
	if _, err := gitSafeCheckout(ctx, before, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(worktree, "bazel-old"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, "bazel-old", "value"), []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx.WorkspacePath = root
	if _, err := gitSafeCheckout(ctx, before, nil); err == nil {
		t.Fatal("expected stale worktree to be rejected")
	}
}
