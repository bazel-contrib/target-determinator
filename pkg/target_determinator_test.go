package pkg

import (
	"fmt"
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
