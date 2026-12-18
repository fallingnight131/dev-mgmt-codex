package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestThresholdsAreExact(t *testing.T) {
	for _, tc := range []struct {
		n       counts
		percent int64
		pass    bool
	}{
		{counts{}, 95, false}, {counts{85, 100}, 85, true}, {counts{95, 100}, 95, true},
		{counts{94999, 100000}, 95, false}, {counts{84999, 100000}, 85, false},
	} {
		if tc.n.passes(tc.percent) != tc.pass {
			t.Fatalf("unexpected pass for %+v", tc)
		}
	}
}

func TestProfileValidation(t *testing.T) {
	files := map[string][]function{"a.go": {{"work", 1, 10}, {"keep", 12, 20}}, "b.go": {{"remove", 1, 4}}}
	groups := []group{{"critical", "a.work b"}}
	profile := "mode: atomic\n" + core + "a.go:1.2,5.1 18 20\n" + core + "a.go:12.2,19.1 5 1\n" + core + "b.go:1.1,4.2 2 0\n"
	all, risk, e := measure(strings.NewReader(profile), files, groups)
	if e != nil || all != (counts{23, 25}) || len(risk) != 1 || risk[0] != (counts{18, 20}) || risk[0].passes(95) {
		t.Fatal(all, risk, e)
	}
	for _, raw := range []string{"", "mode: set\n", profile + core + "bad\n", profile + core + "b.go:1.1,4.2 2 1\n", profile + core + "other.go:1.1,2.1 1 0\n", strings.Replace(profile, "12.2,19.1", "2.2,3.1", 1)} {
		if _, _, e := measure(strings.NewReader(raw), files, groups); e == nil {
			t.Fatalf("invalid profile accepted: %q", raw)
		}
	}
	for _, g := range [][]group{{{"missing", "a.unknown"}}, {{"first", "a"}, {"overlap", "a.keep"}}} {
		if _, e := classify(files, g); e == nil {
			t.Fatal("invalid risk selection", g)
		}
	}
}

func TestAllRiskSelectorsExist(t *testing.T) {
	files, err := functions(filepath.Join("..", "..", "internal", "dm"))
	if err != nil {
		t.Fatal(err)
	}
	owners, err := classify(files, risks)
	if err != nil {
		t.Fatal(err)
	}
	if len(owners) == 0 {
		t.Fatal("risk scope is empty")
	}
}

func TestDuplicateMethodNamesAndSpans(t *testing.T) {
	files := map[string][]function{"ops.go": {{"save", 1, 3}, {"save", 5, 7}}}
	one := "mode: set\n" + core + "ops.go:1.1,3.2 4 1\n"
	both := one + core + "ops.go:5.1,7.2 1 0\n"
	for _, profile := range []string{one, strings.Replace(both, "3.2", "4.2", 1), strings.Replace(both, "7.2", "2.2", 1)} {
		if _, _, e := measure(strings.NewReader(profile), files, nil); e == nil {
			t.Fatal("accepted incomplete method or invalid span")
		}
	}
	if all, _, e := measure(strings.NewReader(both), files, nil); e != nil || all != (counts{4, 5}) {
		t.Fatal(all, e)
	}
}

func TestEveryThresholdApplies(t *testing.T) {
	groups := []group{{"commit", "commit"}, {"deploy", "deploy"}}
	for _, tt := range []struct {
		all, commit, deploy counts
		pass                bool
	}{
		{counts{850, 1000}, counts{95, 100}, counts{95, 100}, true},
		{counts{849, 1000}, counts{100, 100}, counts{100, 100}, false},
		{counts{991, 1000}, counts{100, 100}, counts{94, 100}, false},
		{counts{991, 1000}, counts{94, 100}, counts{100, 100}, false},
	} {
		var out strings.Builder
		e := report(&out, tt.all, []counts{tt.commit, tt.deploy}, groups)
		if (e == nil) != tt.pass || strings.Contains(out.String(), "FAIL") == tt.pass {
			t.Fatal(out.String(), e)
		}
	}
}
