package dm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArtifactImportFailures(t *testing.T) {
	s, w, x := cleanupFixture(t)
	in := saveAssetArgs{ID: "fresh", Scene: "report", Source: "r1", Kind: "reports", Files: []string{"first.md", "second.txt"}, Reviewed: true}
	before := content(t, s.file(meta+"/"+artifactFile))
	refused := func(actor *workspace, a saveAssetArgs) {
		t.Helper()
		_, e := actor.importAsset(a, nil)
		wantError(t, e, "")
		if content(t, s.file(meta+"/"+artifactFile)) != before {
			t.Fatal("failed import changed the index")
		}
	}
	for _, change := range []func(*saveAssetArgs){
		func(a *saveAssetArgs) { a.ID = "../outside" },
		func(a *saveAssetArgs) { a.Kind = "deliverables" },
		func(a *saveAssetArgs) { a.Kind = "acceptance" },
		func(a *saveAssetArgs) { a.Reviewed = false },
		func(a *saveAssetArgs) { a.Source = sampleAssignment + "sample-secret" },
		func(a *saveAssetArgs) { a.Task = "missing" },
		func(a *saveAssetArgs) { a.ID = x.ID },
		func(a *saveAssetArgs) { a.Task = "1"; a.Batch = "expired" },
	} {
		a := in
		change(&a)
		refused(w, a)
	}
	outsider := s.workspace("other")
	refused(outsider, in)
	write(t, s.file("danger.txt"), sampleAssignment+"sample-secret")
	write(t, s.file("other/FIRST.md"), "unrelated")
	for _, path := range []string{"../outside", ".env", "danger.txt", "other/FIRST.md", "missing.txt"} {
		a := in
		a.Files = []string{"first.md", path}
		refused(w, a)
	}
	a := in
	a.Task = "1"
	refused(outsider, a)
	a.Batch = "active"
	brokenRecord(t, w, acceptanceFile, func() error { _, e := w.importAsset(a, nil); return e })
	must(t, w.save(acceptanceFile, acceptance{Active: &batch{ID: a.Batch}}))
	refused(w, a)
	brokenRecord(t, w, artifactFile, func() error { _, e := w.importAsset(in, nil); return e })
	if folderName(" . ") != "输出" || folderName(strings.Repeat("测", 40)) != strings.Repeat("测", 36) {
		t.Fatal("unsafe or truncated title")
	}
	wantError(t, copyNew(s.dir, s.file("ignore")), "")
	wantError(t, copyNew(s.file("first.md"), s.file("second.txt")), "")
	if content(t, s.file("second.txt")) != "two" {
		t.Fatal("replaced an existing target")
	}
	forged := x
	forged.Dir = "artifacts/../elsewhere"
	forged.Files = []storedFile{{Path: forged.Dir + "/test.md"}}
	wantError(t, w.verifyAsset(forged), "")
	wantError(t, w.checkEvidence(x.ID, "other", ""), "不匹配")
	if out := s.ok("lead", "artifact list", Object{"scene": "other"}); len(out["items"].([]any)) != 0 {
		t.Fatal(out)
	}
}

func TestArtifactImportRollback(t *testing.T) {
	s, w, _ := cleanupFixture(t)
	in := saveAssetArgs{ID: "receipt", Task: "1", Scene: "表格", Source: "v2", Files: []string{"first.md", "second.txt"}, Reviewed: true}
	bad := rejectRecord(t, w, artifactFile, 1)
	y, e := bad.importAsset(in, nil)
	wantError(t, e, errInterrupted.Error())
	if y.Dir == "" || exists(s.file(y.Dir)) || content(t, s.file("second.txt")) != "two" {
		t.Fatal("failed receipt left partial output or damaged its source")
	}
	_, e = w.asset(in.ID)
	wantError(t, e, "未登记")
	// An editor changes a generated file just before the receipt fails.
	edit := *w
	edit.saveRecord = func(_ string, val any) error {
		items := val.(assets).Items
		dir := s.file(items[len(items)-1].Dir)
		write(t, filepath.Join(dir, "first.md"), "manual")
		write(t, filepath.Join(dir, "mine.txt"), "new")
		return errInterrupted
	}
	y, e = edit.importAsset(in, nil)
	wantError(t, e, errInterrupted.Error())
	if content(t, s.file(y.Files[0].Path)) != "manual" || content(t, s.file(y.Dir+"/mine.txt")) != "new" {
		t.Fatal("rollback clobbered user data")
	}
}

func TestArtifactProtectionAndSamples(t *testing.T) {
	s, w, x := cleanupFixture(t)
	old := cleanupInput(t, w)
	a := confirmAsset{ID: x.ID, Confirm: true}
	_, e := deliver(w, confirmAsset{ID: x.ID})
	wantError(t, e, "REQUIRES_CONFIRMATION")
	for _, v := range []confirmAsset{{ID: x.ID}, {ID: "missing", Confirm: true}} {
		_, e = keepAsset(w, v)
		wantError(t, e, "")
	}
	_, e = keepAsset(s.workspace("other"), a)
	wantError(t, e, "职责")
	brokenRecord(t, w, artifactFile, func() error { _, e := keepAsset(w, a); return e })
	brokenRecord(t, w, artifactFile, func() error { _, e := listAssets(w, listAssetsArgs{}); return e })
	brokenRecord(t, w, artifactFile, func() error { _, e := w.asset(x.ID); return e })
	_, e = keepAsset(rejectRecord(t, w, artifactFile, 1), a)
	wantError(t, e, errInterrupted.Error())
	if cleanupInput(t, w).Plan != old.Plan {
		t.Fatal("failed keep changed cleanup decision")
	}
	for range 2 {
		out, e := keepAsset(w, a)
		must(t, e)
		if !out.(artifact).Keep {
			t.Fatal("keep flag not set")
		}
	}
	_, e = cleanupArtifacts(w, old)
	wantError(t, e, "计划已变化")
	sample := baseline{ID: "v1", Asset: x.ID, Scope: "首页", Conditions: "同一输入"}
	b := baselineArgs{Sample: sample, Confirm: true}
	_, e = setBaseline(s.workspace("other"), b)
	wantError(t, e, "职责")
	for _, v := range []baseline{{}, {ID: "v1", Asset: "missing", Scope: "page", Conditions: "same"}, {ID: "v2", Asset: x.ID, Scope: "p", Conditions: "s", Replaces: "missing"}} {
		_, e = setBaseline(w, baselineArgs{Sample: v, Confirm: true})
		wantError(t, e, "")
	}
	brokenRecord(t, w, baselineFile, func() error { _, e := setBaseline(w, b); return e })
	_, e = setBaseline(w, b)
	must(t, e)
	b.Sample.Replaces = "v1"
	b.Sample.ID = "v2"
	_, e = setBaseline(w, b)
	must(t, e)
	pinned, e := w.pinSamples([]string{"v1", "v2"})
	must(t, e)
	if len(pinned) != 2 || pinned["v2"].Sample.Replaces != "v1" {
		t.Fatal("baseline history lost")
	}
	_, e = w.pinSamples([]string{"unknown"})
	wantError(t, e, "无此基准")
	write(t, s.file(x.Files[0].Path), "modified")
	_, e = keepAsset(w, a)
	wantError(t, e, "修改")
}

func TestNullSampleIndex(t *testing.T) {
	s, w, x := cleanupFixture(t)
	path := s.file(meta + "/" + baselineFile)
	write(t, path, "null\n")
	_, e := cleanupArtifacts(w, cleanupArgs{})
	if e == nil {
		t.Error("cleanup treated an unreadable baseline registry as an empty set")
	}
	_, e = setBaseline(w, baselineArgs{Sample: baseline{ID: "v1", Asset: x.ID, Scope: "score", Conditions: "same input"}, Confirm: true})
	wantError(t, e, "基准")
	if content(t, path) != "null\n" {
		t.Fatal("damaged registry overwritten")
	}
}

func TestComparisonInputs(t *testing.T) {
	s, w, x := cleanupFixture(t)
	img := s.file("first.png")
	sampleImage(t, img, 1)
	sampleImage(t, s.file("second.png"), 2)
	write(t, s.file("invalid.png"), "not an image")
	y, e := w.importAsset(saveAssetArgs{ID: "images", Task: "1", Scene: "page", Source: "next", Files: []string{"first.png", "second.png", "invalid.png"}, Reviewed: true}, nil)
	must(t, e)
	for _, a := range []compareArgs{{Left: x.ID, Right: x.ID}, {Left: "missing", Right: y.ID}, {Left: y.ID, Right: "missing"}, {Left: x.ID, Right: y.ID}, {Left: y.ID, LeftFile: "invalid.png", Right: x.ID}, {Left: x.ID, LeftFile: "other.png", Right: y.ID}} {
		_, e := compareAssets(w, a)
		wantError(t, e, "")
	}
	v, e := compareAssets(w, compareArgs{Left: y.ID, LeftFile: "first.png", Right: x.ID})
	must(t, e)
	if v.(Object)["rendered"] != false {
		t.Fatal("rendered a text file")
	}
	_, e = w.loadImage(artifact{Files: []storedFile{{Path: "../no.png"}}}, "")
	wantError(t, e, "")
	_, e = w.loadImage(artifact{Files: []storedFile{{Path: "absent.png"}}}, "")
	if !os.IsNotExist(e) {
		t.Fatal(e)
	}
}

func TestArtifactPartialCopyRollback(t *testing.T) {
	s, w, x := cleanupFixture(t)
	index, e := w.assets()
	must(t, e)
	sources := []string{s.file("first.md"), s.file("second.txt")}
	// Even if all names match, never claim an existing version directory.
	wantError(t, w.publishAsset(index, x, sources), "")
	must(t, w.verifyAsset(x))
	before := content(t, s.file(meta+"/"+artifactFile))
	for _, test := range []struct{ name, dir, second string }{
		{"outside", "../outside", "second.txt"},
		{"parent occupied", "first.md/nested", "second.txt"},
		{"parent not writable", "artifacts/occupied/page", "second.txt"},
		{"unsafe filename", "artifacts/partial", "../second.txt"},
		{"source disappeared", "artifacts/partial", "missing.txt"},
		{"source changed", "artifacts/partial", "changed.txt"},
	} {
		t.Run(test.name, func(t *testing.T) {
			write(t, s.file("artifacts/occupied"), "user")
			y := x
			y.ID = "copy"
			y.Dir = test.dir
			y.Files = append([]storedFile(nil), x.Files...)
			for i := range y.Files {
				y.Files[i].Path = test.dir + "/" + filepath.Base(x.Files[i].Path)
			}
			inputs := append([]string(nil), sources...)
			switch test.second {
			case "../second.txt":
				y.Files[1].Path = test.dir + "/../second.txt"
			case "missing.txt":
				inputs[1] = s.file("missing.txt")
			case "changed.txt":
				write(t, s.file("changed.txt"), "newer")
				inputs[1] = s.file("changed.txt")
			}
			wantError(t, w.publishAsset(index, y, inputs), "")
			if content(t, s.file(meta+"/"+artifactFile)) != before || content(t, s.file("artifacts/occupied")) != "user" {
				t.Fatal("unexpected mutation")
			}
			if test.second == "changed.txt" {
				if content(t, s.file(y.Files[1].Path)) != "newer" {
					t.Fatal("removed an unverified copy")
				}
			} else if exists(s.file("artifacts/partial")) {
				t.Fatal("partial copy was not rolled back")
			}
		})
	}
}

func TestBrokenSampleReferences(t *testing.T) {
	s, w, x := cleanupFixture(t)
	for _, raw := range []string{"", "v1: null\n", "v1:\n  sample:\n    id: other\n    artifact: example\n"} {
		write(t, s.file(meta+"/"+baselineFile), raw)
		_, e := w.pinSamples([]string{"v1"})
		wantError(t, e, "基准")
		_, e = cleanupArtifacts(w, cleanupArgs{})
		wantError(t, e, "基准")
		must(t, w.verifyAsset(x))
	}
}

func TestArtifactComparisonRollback(t *testing.T) {
	s, w, x := cleanupFixture(t)
	for i, id := range []string{"old", "new"} {
		sampleImage(t, s.file("page.png"), uint8(i+1))
		_, e := w.importAsset(saveAssetArgs{ID: id, Task: "1", Scene: "page", Source: id, Files: []string{"page.png"}, Reviewed: true}, nil)
		must(t, e)
	}
	args := compareArgs{Left: "old", Right: "new"}
	before := content(t, s.file(meta+"/"+artifactFile))
	_, e := compareAssets(rejectRecord(t, w, artifactFile, 1), args)
	wantError(t, e, errInterrupted.Error())
	cache := s.file(meta + "/cache")
	temps, e := filepath.Glob(filepath.Join(cache, "compare-*"))
	must(t, e)
	if len(temps) != 0 || content(t, s.file(meta+"/"+artifactFile)) != before {
		t.Fatal("incomplete comparison or leaked cache")
	}
	must(t, os.Rename(cache, cache+".original"))
	linkDir(t, t.TempDir(), cache)
	_, e = compareAssets(w, args)
	wantError(t, e, "链接")
	linked := s.file("artifacts/reports")
	if exists(linked) {
		must(t, os.Rename(linked, linked+".original"))
	}
	linkDir(t, t.TempDir(), linked)
	_, e = w.importAsset(saveAssetArgs{Scene: "report", Kind: "reports", Source: "v1", Files: []string{"first.md"}, Reviewed: true}, nil)
	wantError(t, e, "链接")
	dir := s.file(x.Dir)
	must(t, os.Rename(dir, dir+".saved"))
	linkDir(t, dir+".saved", dir)
	wantError(t, w.verifyAsset(x), "链接")
	if content(t, dir+".saved/first.md") != "one" {
		t.Fatal("altered source through link")
	}
}
