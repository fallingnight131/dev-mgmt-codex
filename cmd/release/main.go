// Command release creates local archives and checksums. It never publishes.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/fallingnight131/dev-mgmt-codex/internal/dm"
)

type platform struct{ system, arch string }

func (p platform) binary() string {
	if p.system == "windows" {
		return "dev-mgmt.exe"
	}
	return "dev-mgmt"
}
func (p platform) name() string {
	return "dev-mgmt_" + dm.Version + "_" + p.system + "_" + p.arch + ".zip"
}

func (p platform) verify(b []byte) error {
	r := bytes.NewReader(b)
	arm := p.arch == "arm64"
	switch p.system {
	case "windows":
		f, e := pe.NewFile(r)
		if e != nil {
			return e
		}
		defer f.Close()
		if arm && f.Machine == pe.IMAGE_FILE_MACHINE_ARM64 || !arm && f.Machine == pe.IMAGE_FILE_MACHINE_AMD64 {
			return nil
		}
	case "linux":
		f, e := elf.NewFile(r)
		if e != nil {
			return e
		}
		defer f.Close()
		if arm && f.Machine == elf.EM_AARCH64 || !arm && f.Machine == elf.EM_X86_64 {
			return nil
		}
	case "darwin":
		f, e := macho.NewFile(r)
		if e != nil {
			return e
		}
		defer f.Close()
		if arm && f.Cpu == macho.CpuArm64 || !arm && f.Cpu == macho.CpuAmd64 {
			return nil
		}
	}
	return errors.New("target architecture mismatch")
}
func add(z *zip.Writer, name string, b []byte, mode os.FileMode) error {
	hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
	hdr.SetMode(mode)
	dst, e := z.CreateHeader(hdr)
	if e != nil {
		return e
	}
	_, e = dst.Write(b)
	return e
}
func write(p string, b []byte, mode os.FileMode) error {
	if e := os.MkdirAll(filepath.Dir(p), 0755); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(p), ".dm-build-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	if e = os.Chmod(f.Name(), mode); e != nil {
		return e
	}
	return os.Rename(f.Name(), p)
}
func build(p platform) (string, error) {
	tmp, e := os.CreateTemp("dist", ".dm-bin-*")
	if e != nil {
		return "", e
	}
	file := tmp.Name()
	defer os.Remove(file)
	if e = tmp.Close(); e != nil {
		return "", e
	}
	cmd := exec.Command("go", "build", "-mod=readonly", "-buildvcs=false", "-trimpath", "-ldflags=-s -w -buildid=", "-o", file, ".")
	cmd.Env = append(os.Environ(), "GOOS="+p.system, "GOARCH="+p.arch, "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=")
	cmd.Stderr = os.Stderr
	if e = cmd.Run(); e != nil {
		return "", e
	}
	b, e := os.ReadFile(file)
	if e != nil {
		return "", e
	}
	if e = p.verify(b); e != nil {
		return "", e
	}
	var dist bytes.Buffer
	z := zip.NewWriter(&dist)
	if e = add(z, p.binary(), b, 0755); e != nil {
		return "", e
	}
	for _, name := range []string{"INSTALL.md", "README.md", "THIRD_PARTY_NOTICES.txt"} {
		data, e := os.ReadFile(name)
		if e != nil {
			return "", e
		}
		if e = add(z, name, data, 0644); e != nil {
			return "", e
		}
	}
	if e = z.Close(); e != nil {
		return "", e
	}
	out := filepath.Join("dist", p.name())
	if e = write(out, dist.Bytes(), 0644); e != nil {
		return "", e
	}
	blob, e := os.ReadFile(out)
	if e != nil {
		return "", e
	}
	reader, e := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if e != nil {
		return "", e
	}
	if len(reader.File) != 4 || reader.File[0].Name != p.binary() || reader.File[0].Mode()&0111 == 0 {
		return "", errors.New("invalid archive layout")
	}
	for _, entry := range reader.File {
		f, e := entry.Open()
		if e != nil {
			return "", e
		}
		got, e := io.ReadAll(f)
		_ = f.Close()
		if e != nil || len(got) == 0 || entry.Name == p.binary() && !bytes.Equal(got, b) {
			return "", errors.New("archive verification failed")
		}
	}
	if p.system == runtime.GOOS && p.arch == runtime.GOARCH {
		if e = write(filepath.Join("plugins", "dev-mgmt", "bin", p.binary()), b, 0755); e != nil {
			return "", e
		}
	}
	return fmt.Sprintf("%x  %s\n", sha256.Sum256(blob), p.name()), nil
}
func run() error {
	m, e := os.ReadFile("plugins/dev-mgmt/plugin.json")
	if e != nil {
		return e
	}
	var manifest struct{ Name, Version string }
	if e = json.Unmarshal(m, &manifest); e != nil {
		return e
	}
	if manifest.Version != dm.Version || manifest.Name != "dev-mgmt" {
		return errors.New("manifest version mismatch")
	}
	if e = os.MkdirAll("dist", 0755); e != nil {
		return e
	}
	var sums strings.Builder
	for _, osName := range []string{"darwin", "linux", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			target := platform{osName, arch}
			line, e := build(target)
			if e != nil {
				return fmt.Errorf("%s: %w", target.name(), e)
			}
			sums.WriteString(line)
			fmt.Print(line)
		}
	}
	return write("dist/SHA256SUMS", []byte(sums.String()), 0644)
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
