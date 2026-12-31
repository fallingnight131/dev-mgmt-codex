package dm

import (
	"errors"
	"os"
	"path/filepath"
)

// The agent reviews native entry points before adding a recipe. Discovery
// reads just directory entries in an explicitly selected checkout/module;
// never evaluate a package script, run a wrapper or copy its commands.
func (w *workspace) discoverBuild(q buildQuery) (map[string][]string, error) {
	if valid(q.Repo) != nil {
		return nil, errors.New("发现编译入口需要指定内部仓库")
	}
	var g git
	var err error
	if q.Task == "" {
		_, g, err = w.repo(q.Repo)
	} else {
		var t task
		t, err = w.task(q.Task)
		if err == nil {
			g, err = w.checkout(t, q.Repo, false)
		}
	}
	if err != nil {
		return nil, err
	}
	dir, err := runPath(g.dir, q.Cwd)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	found := map[string][]string{}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		name := entry.Name()
		var stack string
		switch name {
		case "Cargo.toml", "Cargo.lock", "rust-toolchain", "rust-toolchain.toml":
			stack = "cargo"
		case "package.json", "yarn.lock", "pnpm-lock.yaml", "package-lock.json", "bun.lock", "pnpm-workspace.yaml":
			stack = "node"
		case "go.mod", "go.work", "go.sum":
			stack = "go"
		case "pyproject.toml", "uv.lock", "poetry.lock", "setup.py", "requirements.txt":
			stack = "python"
		case "pom.xml", "mvnw", "mvnw.cmd":
			stack = "maven"
		case "gradlew", "gradlew.bat", "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts":
			stack = "gradle"
		case "CMakeLists.txt", "CMakePresets.json", "CMakeUserPresets.json":
			stack = "cmake"
		case "global.json", "Directory.Build.props":
			stack = "dotnet"
		case "Makefile", "Taskfile.yml", "justfile", "Dockerfile", "BUILD.bazel", "build.zig":
			stack = "project"
		default:
			switch filepath.Ext(name) {
			case ".sln", ".slnx", ".csproj", ".vbproj", ".fsproj":
				stack = "dotnet"
			default:
				continue
			}
		}
		if portable(name) && safeObject(name) == nil && len(found[stack]) < 32 {
			found[stack] = append(found[stack], name)
		}
	}
	return found, nil
}
