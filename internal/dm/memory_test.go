package dm

import (
	"strings"
	"testing"
)

func TestMemory(t *testing.T) {
	s := lab(t)
	s.setup(Object{})
	write(t, s.file("build.txt"), "v1")
	base := Object{"id": "tool", "topic": "构建版本", "kind": "technical", "text": "JDK 11", "source": "README", "scope": "project", "evidence": "build 通过", "files": []string{"build.txt"}}
	rec := Object{"fact": base, "state": "active"}
	s.ok("ops", "memory put", rec)
	conflict := s.fail("lead", "memory put", rec)
	if !strings.Contains(conflict["error"].(string), "STALE_REVISION") {
		t.Fatal(conflict)
	}
	s.ok("lead", "memory put", Object{"state": "active", "fact": Object{"id": "test", "topic": "依赖", "scope": "project", "kind": "experience", "source": "CI", "text": "使用对应工具链", "evidence": "CI", "references": []string{"tool"}}})
	rule := Object{"state": "active", "fact": Object{"id": "rule", "topic": "产品名称", "kind": "decision", "text": "样例", "scope": "project", "source": "用户明确指定"}}
	s.fail("ops", "memory put", rule)
	rule["confirm"] = true
	s.ok("ops", "memory put", rule)
	one := s.ok("lead", "memory read", nil)
	if len(one["items"].([]any)) != 3 {
		t.Fatal(one)
	}
	s.ok("lead", "memory ack", one["cursor"].(Object))
	write(t, s.file("build.txt"), "v2")
	two := s.ok("lead", "memory read", nil)
	if len(two["items"].([]any)) != 0 || len(two["changes"].([]any)) != 2 {
		t.Fatal(two)
	}
	if n := s.ok("ops", "memory read", nil); len(n["items"].([]any)) != 1 {
		t.Fatal(n)
	}
	if exists(s.file(meta+"/memory/current/tool.yaml")) || !exists(s.file(meta+"/memory/pending/tool.yaml")) {
		t.Fatal("stale paths")
	}
	base["text"] = "JDK 17"
	rec["reason"] = "构建文件更新"
	rec["revision"] = 2
	s.ok("ops", "memory put", rec)
	base["text"] = "password = " + strings.Repeat("fixture", 3)
	rec["revision"] = 3
	s.fail("ops", "memory put", rec)
}
