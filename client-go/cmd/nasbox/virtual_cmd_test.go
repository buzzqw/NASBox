package main

import (
	"reflect"
	"testing"

	"nasbox-go/internal/state"
)

func TestExpandEvictTargets(t *testing.T) {
	entries := map[string]state.EntryState{
		"a.txt":          {Digest: "d1"},
		"dir/b.txt":      {Digest: "d2"},
		"dir/sub/c.txt":  {Digest: "d3"},
		"dir2/d.txt":     {Digest: "d4"},
		"ghost.txt":      {Digest: ""}, // tombstone: never evicted
		"untracked-note": {},           // no digest: skipped everywhere
	}
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"a.txt"}, []string{"a.txt"}},
		{[]string{"dir"}, []string{"dir/b.txt", "dir/sub/c.txt"}},
		{[]string{"."}, []string{"a.txt", "dir/b.txt", "dir/sub/c.txt", "dir2/d.txt"}},
		{[]string{"nope"}, nil},
		{[]string{"ghost.txt"}, nil},
		{[]string{"a.txt", "dir2"}, []string{"a.txt", "dir2/d.txt"}},
		{[]string{"../escape"}, nil},
	}
	for _, tc := range cases {
		got := expandEvictTargets(entries, tc.args)
		if len(got) != len(tc.want) || (len(got) > 0 && !reflect.DeepEqual(got, tc.want)) {
			t.Fatalf("expand(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}
