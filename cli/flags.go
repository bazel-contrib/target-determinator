package cli

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/bazel-contrib/target-determinator/common"
	"github.com/bazel-contrib/target-determinator/pkg"
	"github.com/bazel-contrib/target-determinator/version"
)

type IgnoreFileFlag []common.RelPath

func (i *IgnoreFileFlag) stringSlice() []string {
	var stringSlice []string
	for _, p := range *i {
		stringSlice = append(stringSlice, p.String(), "/")
	}
	return stringSlice
}

func (i *IgnoreFileFlag) String() string {
	return "[" + strings.Join(i.stringSlice(), ", ") + "]"
}

func (i *IgnoreFileFlag) Set(value string) error {
	*i = append(*i, common.NewRelPath(value))
	return nil
}

type EnforceCleanFlag int

const (
	EnforceClean EnforceCleanFlag = iota
	AllowIgnored
	AllowDirty
)

func (e EnforceCleanFlag) String() string {
	switch e {
	case EnforceClean:
		return "enforce-clean"
	case AllowIgnored:
		return "allow-ignored"
	case AllowDirty:
		return "allow-dirty"
	}
	return ""
}

func (e *EnforceCleanFlag) Set(value string) error {
	switch value {
	case "enforce-clean":
		*e = EnforceClean
	case "allow-ignored":
		*e = AllowIgnored
	case "allow-dirty":
		*e = AllowDirty
	default:
		return fmt.Errorf("invalid value for --enforce-clean: %v", value)
	}
	return nil
}

type CommonFlags struct {
	Version                                bool
	WorkingDirectory                       *string
	BazelPath                              *string
	BazelStartupOpts                       *MultipleStrings
	BazelOpts                              *MultipleStrings
	EnforceCleanRepo                       EnforceCleanFlag
	DeleteCachedWorktree                   bool
	IgnoredFiles                           *IgnoreFileFlag
	BeforeQueryErrorBehavior               *string
	TargetsFlag                            *string
	AnalysisCacheClearStrategy             *string
	CompareQueriesAroundAnalysisCacheClear bool
	FilterIncompatibleTargets              bool
	CacheDirectory                         *string
	NoCacheResults                         bool
}

func StrPtr() *string {
	var s string
	return &s
}

func RegisterCommonFlags() *CommonFlags {
	commonFlags := CommonFlags{
		Version:                                false,
		WorkingDirectory:                       StrPtr(),
		BazelPath:                              StrPtr(),
		BazelStartupOpts:                       &MultipleStrings{},
		BazelOpts:                              &MultipleStrings{},
		EnforceCleanRepo:                       AllowIgnored,
		DeleteCachedWorktree:                   false,
		IgnoredFiles:                           &IgnoreFileFlag{},
		BeforeQueryErrorBehavior:               StrPtr(),
		TargetsFlag:                            StrPtr(),
		AnalysisCacheClearStrategy:             StrPtr(),
		CompareQueriesAroundAnalysisCacheClear: false,
		FilterIncompatibleTargets:              true,
		CacheDirectory:                         StrPtr(),
		NoCacheResults:                         false,
	}
	flag.BoolVar(&commonFlags.Version, "version", false, "Print the version of the tool, then stop.")
	flag.StringVar(commonFlags.WorkingDirectory, "working-directory", ".", "Directory to query.")
	flag.StringVar(commonFlags.BazelPath, "bazel", "bazel",
		"Bazel binary to run. Use a file name on $PATH, or an absolute or relative path.")
	flag.Var(commonFlags.BazelStartupOpts, "bazel-startup-opts", "Startup options to give to Bazel. For options such as '--bazelrc', use relative paths for files in the repository. This is necessary because TD can check out the repository in a temporary directory.")
	flag.Var(commonFlags.BazelOpts, "bazel-opts", "Options to give to Bazel. TD gives these options to the build and cquery commands. Use relative paths for files in the repository (see --bazel-startup-opts).")
	flag.Var(&commonFlags.EnforceCleanRepo, "enforce-clean",
		fmt.Sprintf("Use --enforce-clean=%v to fail if the repository is not clean. Use --enforce-clean=%v to allow ignored untracked files (the default). Use --enforce-clean=allow-dirty to allow all changes.",
			EnforceClean.String(), AllowIgnored.String()))
	flag.BoolVar(&commonFlags.DeleteCachedWorktree, "delete-cached-worktree", false,
		"Delete the worktrees that TD creates after use. If you keep them, later runs can be faster.")
	flag.Var(commonFlags.IgnoredFiles, "ignore-file",
		"Files to ignore for git operations. Paths are relative to the working directory. TD does not use changes to these files to find affected targets.")
	flag.StringVar(commonFlags.BeforeQueryErrorBehavior, "before-query-error-behavior", "ignore-and-build-all", "Action to do if the query of the 'before' revision fails. Accepted values: fatal, ignore-and-build-all.")
	flag.StringVar(commonFlags.TargetsFlag, "targets", "//...",
		"Targets to consider. Accepts any valid `bazel query` expression (see https://bazel.build/reference/query).")
	flag.StringVar(commonFlags.AnalysisCacheClearStrategy, "analysis-cache-clear-strategy", "skip", "Method to clear the analysis cache. Accepted values: skip, shutdown, discard.")
	flag.BoolVar(&commonFlags.CompareQueriesAroundAnalysisCacheClear, "compare-queries-around-analysis-cache-clear", false, "Compare the query results from before and after each analysis cache clear. This is a temporary flag for real-world analysis.")
	flag.BoolVar(&commonFlags.FilterIncompatibleTargets, "filter-incompatible-targets", true, "Remove incompatible targets from the set of affected targets.")
	flag.StringVar(commonFlags.CacheDirectory, "cache-dir", defaultCacheDir(), "Cache directory. TD uses it to prevent repeated computations. Note: the results cache key does not include the home bazelrc file, the system bazelrc file, environment variables, or the host hardware and OS. If necessary, use --nocache_results.")
	flag.BoolVar(&commonFlags.NoCacheResults, "nocache_results", false, "Do not load results from the cache. Do not save results to the cache.")
	return &commonFlags
}

func defaultCacheDir() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		log.Printf("failed to determine home dir: %v. Caching will be disabled.", err)
	}
	return path.Join(homeDir, ".cache", "target-determinator")
}

type CommonConfig struct {
	Context        *pkg.Context
	RevisionBefore pkg.LabelledGitRev
	Targets        pkg.TargetsList
}

// ValidateCommonFlags ensures that the argument follow the right format
func ValidateCommonFlags(commandName string, flags *CommonFlags) (targetPattern string, err error) {
	if flags.Version {
		fmt.Printf("%s %s\n", commandName, version.Version)
		os.Exit(0)
	}

	positional := flag.Args()
	if len(positional) != 1 {
		return "", fmt.Errorf("expected one positional argument, <before-revision>, but got %d", len(positional))
	}
	return positional[0], nil

}

func ResolveCommonConfig(commonFlags *CommonFlags, beforeRevStr string) (*CommonConfig, error) {

	// Context attributes

	workingDirectory, err := filepath.Abs(*commonFlags.WorkingDirectory)
	if err != nil {
		return nil, fmt.Errorf("failed to get working directory from %v: %w", *commonFlags.WorkingDirectory, err)
	}

	currentBranch, err := pkg.GitRevParse(workingDirectory, "HEAD", true)
	if err != nil {
		return nil, fmt.Errorf("failed to get current git revision: %w", err)
	}

	afterRev, err := pkg.NewLabelledGitRev(workingDirectory, currentBranch, "after")
	if err != nil {
		return nil, fmt.Errorf("failed to resolve the \"after\" (i.e. original) git revision: %w", err)
	}

	bazelCmd := pkg.DefaultBazelCmd{
		BazelPath:        *commonFlags.BazelPath,
		BazelStartupOpts: *commonFlags.BazelStartupOpts,
		BazelOpts:        *commonFlags.BazelOpts,
	}

	outputBase, err := pkg.BazelOutputBase(workingDirectory, bazelCmd)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve the bazel output base: %w", err)
	}

	context := &pkg.Context{
		WorkspacePath:                          workingDirectory,
		OriginalRevision:                       afterRev,
		BazelCmd:                               bazelCmd,
		BazelOutputBase:                        outputBase,
		DeleteCachedWorktree:                   commonFlags.DeleteCachedWorktree,
		IgnoredFiles:                           *commonFlags.IgnoredFiles,
		BeforeQueryErrorBehavior:               *commonFlags.BeforeQueryErrorBehavior,
		AnalysisCacheClearStrategy:             *commonFlags.AnalysisCacheClearStrategy,
		CompareQueriesAroundAnalysisCacheClear: commonFlags.CompareQueriesAroundAnalysisCacheClear,
		FilterIncompatibleTargets:              commonFlags.FilterIncompatibleTargets,
		EnforceCleanRepo:                       commonFlags.EnforceCleanRepo == EnforceClean,
		CacheDirectory:                         *commonFlags.CacheDirectory,
		NoCacheResults:                         commonFlags.NoCacheResults,
	}

	// Non-context attributes

	beforeRev, err := pkg.NewLabelledGitRev(workingDirectory, beforeRevStr, "before")
	if err != nil {
		return nil, fmt.Errorf("failed to resolve the \"before\" git revision: %w", err)
	}

	targetsList, err := pkg.ParseTargetsList(*commonFlags.TargetsFlag)
	if err != nil {
		return nil, fmt.Errorf("failed to parse targets: %w", err)
	}

	return &CommonConfig{
		Context:        context,
		RevisionBefore: beforeRev,
		Targets:        targetsList,
	}, nil
}

type MultipleStrings []string

func (s *MultipleStrings) String() string {
	return fmt.Sprintf("%v", MultipleStrings{})
}

func (s *MultipleStrings) Set(value string) error {
	*s = append(*s, value)
	return nil
}
