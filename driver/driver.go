// driver is a binary for driving a CI process based on the affected targets.
// Though the general flow of "determine targets" -> "run tests" -> "package binaries" could ideally
// be modelled as independent processes feeding into each other, in practice it can be useful to
// orchestrate these stages using a single high-context driver.
// For instance, the test phase should ideally be just `bazel test [targets]` but:
//  1. `bazel test [only-buildable-non-testable-targets] errors
//  2. `bazel test [no targets]` errors.
// Accordingly, being able to write logic in a programming language can be useful.

package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/bazel-contrib/target-determinator/cli"
	"github.com/bazel-contrib/target-determinator/pkg"
	"github.com/bazel-contrib/target-determinator/third_party/protobuf/bazel/analysis"
	gazelle_label "github.com/bazelbuild/bazel-gazelle/label"
)

type driverFlags struct {
	commonFlags             *cli.CommonFlags
	targetPatternFile       string
	revisionBefore          string
	manualTestMode          string
	forceUseOfBuildForTests bool
}

type config struct {
	Context        *pkg.Context
	RevisionBefore pkg.LabelledGitRev
	Targets        pkg.TargetsList
	// One of "run" or "skip".
	ManualTestMode          string
	TargetPatternFile       string
	forceUseOfBuildForTests bool
}

func main() {
	flags, err := parseFlags()
	if err != nil {
		fmt.Fprintf(flag.CommandLine.Output(), "Failed to parse flags: %v\n", err)
		fmt.Fprintf(flag.CommandLine.Output(), "Usage of %s:\n", os.Args[0])
		fmt.Fprintf(flag.CommandLine.Output(), "  %s <before-revision>\n", filepath.Base(os.Args[0]))
		fmt.Fprintf(flag.CommandLine.Output(), "Where <before-revision> is any commit revision, for example: a full commit hash, a short commit hash, a tag, or a branch.\n")
		fmt.Fprintf(flag.CommandLine.Output(), "Optional flags:\n")
		flag.PrintDefaults()
		os.Exit(1)
	}

	config, err := resolveConfig(*flags)
	if err != nil {
		log.Fatalf("Error during preprocessing: %v", err)
	}

	var targets []gazelle_label.Label
	targetsSet := make(map[gazelle_label.Label]struct{})
	commandVerb := "build"

	log.Println("Discovering affected targets")
	callback := func(label gazelle_label.Label, differences []pkg.Difference, configuredTarget *analysis.ConfiguredTarget) {
		if config.ManualTestMode == "skip" && isTaggedManual(configuredTarget) {
			return
		}
		if _, seen := targetsSet[label]; seen {
			return
		}
		targets = append(targets, label)
		targetsSet[label] = struct{}{}
		// This is not an ideal heuristic, ideally cquery would expose to us whether a target is a test target.
		if strings.HasSuffix(configuredTarget.GetTarget().GetRule().GetRuleClass(), "_test") && !flags.forceUseOfBuildForTests {
			commandVerb = "test"
		}

	}

	if err := pkg.WalkAffectedTargets(config.Context,
		config.RevisionBefore,
		config.Targets,
		false,
		callback); err != nil {
		log.Fatal(err)
	}

	if len(targets) == 0 {
		log.Println("No targets were affected, not running Bazel")
		os.Exit(0)
	}

	log.Printf("Discovered %d affected targets", len(targets))

	var targetPatternFile *os.File
	if config.TargetPatternFile != "" {
		targetPatternFile, err = os.OpenFile(config.TargetPatternFile, os.O_RDWR|os.O_CREATE, 0755)
		if err != nil {
			log.Fatalf("Failed to open target pattern file: %v", err)
		}
	} else {
		targetPatternFile, err = os.CreateTemp("", "")
		if err != nil {
			log.Fatalf("Failed to create temporary file for target patterns: %v", err)
		}
	}
	for _, target := range targets {
		if _, err := targetPatternFile.WriteString(target.String()); err != nil {
			log.Fatalf("Failed to write target pattern to target pattern file: %v", err)
		}
		if _, err := targetPatternFile.WriteString("\n"); err != nil {
			log.Fatalf("Failed to write target pattern to target pattern file: %v", err)
		}
	}
	if err := targetPatternFile.Sync(); err != nil {
		log.Fatalf("Failed to sync target pattern file: %v", err)
	}
	if err := targetPatternFile.Close(); err != nil {
		log.Fatalf("Failed to close target pattern file: %v", err)
	}

	log.Printf("Running %s on %d targets", commandVerb, len(targets))
	result, err := config.Context.BazelCmd.Execute(
		pkg.BazelCmdConfig{Dir: config.Context.WorkspacePath, Stdout: os.Stdout, Stderr: os.Stderr},
		nil, commandVerb, "--target_pattern_file", targetPatternFile.Name())

	if result != 0 || err != nil {
		log.Fatal(err)
	}
}

func isTaggedManual(target *analysis.ConfiguredTarget) bool {
	for _, attr := range target.GetTarget().GetRule().GetAttribute() {
		if attr.GetName() == "tags" {
			for _, tag := range attr.GetStringListValue() {
				if tag == "manual" {
					return true
				}
			}
		}
	}
	return false
}

func parseFlags() (*driverFlags, error) {
	var flags driverFlags
	flags.commonFlags = cli.RegisterCommonFlags()
	flag.StringVar(&flags.manualTestMode, "manual-test-mode", "skip", "Action for affected tests that have the manual tag. Accepted values: run, skip.")
	flag.StringVar(&flags.targetPatternFile, "target-pattern-file", "", "If you set this flag, the driver writes the list of affected targets to this file.")
	flag.BoolVar(&flags.forceUseOfBuildForTests, "force-use-of-build-for-tests", false, "Use the Bazel \"build\" command for all targets, also tests. By default, the driver uses \"build\" or \"test\", based on the rule of the target.")
	flag.Parse()

	if flags.manualTestMode != "run" && flags.manualTestMode != "skip" {
		return nil, fmt.Errorf("unexpected value for flag -manual-test-mode - allowed values: run|skip, saw: %s", flags.manualTestMode)
	}

	var err error
	flags.revisionBefore, err = cli.ValidateCommonFlags("driver", flags.commonFlags)
	if err != nil {
		return nil, err
	}

	return &flags, nil
}

func resolveConfig(flags driverFlags) (*config, error) {
	commonArgs, err := cli.ResolveCommonConfig(flags.commonFlags, flags.revisionBefore)
	if err != nil {
		return nil, err
	}

	return &config{
		Context:                 commonArgs.Context,
		RevisionBefore:          commonArgs.RevisionBefore,
		Targets:                 commonArgs.Targets,
		ManualTestMode:          flags.manualTestMode,
		TargetPatternFile:       flags.targetPatternFile,
		forceUseOfBuildForTests: flags.forceUseOfBuildForTests,
	}, nil
}
