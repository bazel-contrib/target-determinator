package pkg

import (
	"testing"

	"github.com/bazel-contrib/target-determinator/common"
	ss "github.com/bazel-contrib/target-determinator/common/sorted_set"
	"github.com/bazelbuild/bazel-gazelle/label"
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

func Test_MatchingTargetsHasSameContents(t *testing.T) {
	matchingTargets := func(configuration string, names ...string) *MatchingTargets {
		var labels []label.Label
		labelsToConfigurations := make(map[label.Label]*ss.SortedSet[Configuration])
		for _, name := range names {
			l := label.New("", "pkg", name)
			labels = append(labels, l)
			labelsToConfigurations[l] = ss.NewSortedSetFn([]Configuration{NormalizeConfiguration(configuration)}, ConfigurationLess)
		}
		return &MatchingTargets{
			labels:                 ss.NewSortedSetFn(labels, CompareLabels),
			labelsToConfigurations: labelsToConfigurations,
		}
	}

	base := matchingTargets("config1", "a")
	for _, tt := range []struct {
		name  string
		other *MatchingTargets
		want  bool
	}{
		{"same", matchingTargets("config1", "a"), true},
		{"differentLabel", matchingTargets("config1", "b"), false},
		{"additionalLabel", matchingTargets("config1", "a", "b"), false},
		{"differentConfiguration", matchingTargets("config2", "a"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := base.hasSameContents(tt.other); got != tt.want {
				t.Errorf("hasSameContents() = %v, want %v", got, tt.want)
			}
		})
	}
}
