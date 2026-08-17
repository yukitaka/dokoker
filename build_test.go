package main

import (
	"reflect"
	"testing"
)

func TestBuildTagsOf(t *testing.T) {
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"build", "-t", "foo:latest", "."}, []string{"foo:latest"}},
		{[]string{"build", "--tag", "a", "-t=b", "--tag=c", "."}, []string{"a", "b", "c"}},
		{[]string{"build", "."}, nil},
		{[]string{"buildx", "build", "-t", "reg.example.com/foo:v1", "."},
			[]string{"reg.example.com/foo:v1"}},
		{[]string{"buildx", "--builder", "mybuilder", "build", "-t", "foo", "."},
			[]string{"foo"}},
		{[]string{"buildx", "imagetools", "inspect", "foo"}, nil},
		{[]string{"buildx", "ls"}, nil},
	}
	for _, tc := range cases {
		if got := buildTagsOf(tc.args); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("buildTagsOf(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

// A build record is evidence only while the daemon tag still points at the
// image ID it recorded (see analyzeImages); this covers the key/normalize
// contract recordBuild relies on.
func TestBuildRecordKeyNormalization(t *testing.T) {
	if got := normalizeRef("foo"); got != "foo:latest" {
		t.Errorf("normalizeRef(foo) = %q, want foo:latest", got)
	}
	if got := normalizeRef("reg.example.com:5000/foo"); got != "reg.example.com:5000/foo:latest" {
		t.Errorf("normalizeRef host:port = %q", got)
	}
}
