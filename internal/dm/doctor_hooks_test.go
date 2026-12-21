package dm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDoctorHooksIsOptional(t *testing.T) {
	s := lab(t)
	basic := s.ok("", "doctor", nil)["hooks"].(Object)
	assertField(t, basic, "state", "unchecked")
	if !strings.Contains(basic["message"].(string), "doctor hooks") {
		t.Fatal(basic)
	}
	// The test binary has no installed manifest. Do not query a real profile.
	check := s.ok("", "doctor hooks", nil)["hooks"].(Object)
	assertField(t, check, "state", "unknown")
	if exists(s.file(meta)) {
		t.Fatal("install check created project state")
	}
	manifest := s.file("plugin.json")
	write(t, manifest, "{}")
	t.Setenv("PATH", t.TempDir())
	if got := installedHooks(s.dir, manifest); got.State != "unknown" || !strings.Contains(got.Message, "/hooks") {
		t.Fatal("unavailable client", got)
	}
}

func TestDoctorHookReview(t *testing.T) {
	s := lab(t)
	manifest := s.file("plugin.json")
	write(t, manifest, "{}")
	on, off := true, false
	entry := func(event, trust string) listedHook {
		return listedHook{PluginID: pluginID, Source: "plugin", SourcePath: manifest, HandlerType: "command", EventName: event, TrustStatus: trust, Enabled: &on}
	}
	list := hookListing{Hooks: []listedHook{
		entry("userPromptSubmit", "trusted"), entry("stop", "trusted"), entry("postCompact", "managed"),
		{PluginID: "some-other-plugin@private", SourcePath: "private"},
	}}
	check := func(want string) hookReport {
		t.Helper()
		report := reviewHooks(manifest, list)
		b, err := json.Marshal(report)
		must(t, err)
		if report.State != want || strings.Contains(string(b), "private") || strings.Contains(string(b), "plugin.json") {
			t.Fatalf("want %s, got %+v", want, report)
		}
		return report
	}
	if r := check("ready"); len(r.Events) != 3 || strings.Contains(r.Message, "/hooks") {
		t.Fatal(r)
	}
	list.Hooks[1].TrustStatus = "modified"
	if r := check("review"); r.Events["Stop"] != "modified" || !strings.Contains(r.Message, "Stop") || strings.Contains(r.Message, "PostCompact") {
		t.Fatal(r)
	}
	list.Hooks[1].Enabled = &off
	if r := check("disabled"); r.Events["Stop"] != "disabled" || strings.Contains(r.Message, "/hooks") {
		t.Fatal(r)
	}
	list.Hooks[0].TrustStatus = "untrusted"
	if r := check("review"); !strings.Contains(r.Message, "已禁用") || !strings.Contains(r.Message, "/hooks") {
		t.Fatal(r)
	}
	list.Hooks = list.Hooks[:2]
	if r := check("missing"); r.Events["PostCompact"] != "missing" || !strings.Contains(r.Message, "待审核") {
		t.Fatal(r)
	}
	list.Hooks = append(list.Hooks, list.Hooks[0])
	check("unknown")
	list.Hooks = list.Hooks[:1]
	list.Hooks[0].SourcePath = s.file("another-version/plugin.json")
	check("unknown")
	list.Hooks[0] = entry("stop", "unexpected")
	check("unknown")
	list.Hooks[0] = entry("stop", "trusted")
	list.Hooks[0].Enabled = nil
	check("unknown")
	list.Hooks = []listedHook{}
	check("missing")
	list.Errors = []json.RawMessage{json.RawMessage(`"private"`)}
	check("unknown")
}
