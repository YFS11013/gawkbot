package runtimebin

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// stubLookPath swaps the injectable seams for one test and restores them.
func stubLookPath(t *testing.T, resolved string, existing map[string]bool, pathEnv string) {
	t.Helper()
	oldLook, oldStat, oldGetenv := lookPathFn, statFn, getenvFn
	t.Cleanup(func() { lookPathFn, statFn, getenvFn = oldLook, oldStat, oldGetenv })
	lookPathFn = func(name string) (string, error) {
		if resolved == "" {
			return "", os.ErrNotExist
		}
		return resolved, nil
	}
	statFn = func(p string) (os.FileInfo, error) {
		if existing[filepath.Clean(p)] {
			return fakeInfo{}, nil
		}
		return nil, os.ErrNotExist
	}
	getenvFn = func(k string) string {
		if k == "PATH" {
			return pathEnv
		}
		return ""
	}
}

type fakeInfo struct{}

func (fakeInfo) Name() string       { return "fake" }
func (fakeInfo) Size() int64        { return 1 }
func (fakeInfo) Mode() os.FileMode  { return 0o755 }
func (fakeInfo) ModTime() time.Time { return time.Time{} }
func (fakeInfo) IsDir() bool        { return false }
func (fakeInfo) Sys() any           { return nil }

// A .cmd shim in an earlier PATH entry must not shadow a real .exe later
// on PATH: .cmd goes through cmd.exe, which eats newlines in arguments.
func TestLookPathPrefersRealExeOverCmdShim(t *testing.T) {
	npmDir := filepath.FromSlash("C:/npm")
	binDir := filepath.FromSlash("C:/msb-bin")
	exePath := filepath.Join(binDir, "msb.exe")
	stubLookPath(t, filepath.Join(npmDir, "msb.cmd"),
		map[string]bool{filepath.Clean(exePath): true},
		npmDir+string(filepath.ListSeparator)+binDir)
	got, err := LookPath("msb")
	if err != nil {
		t.Fatal(err)
	}
	if got != exePath {
		t.Fatalf("LookPath = %q, want real exe %q", got, exePath)
	}
}

func TestLookPathKeepsCmdShimWhenNoExeExists(t *testing.T) {
	npmDir := filepath.FromSlash("C:/npm")
	shim := filepath.Join(npmDir, "msb.cmd")
	stubLookPath(t, shim, map[string]bool{}, npmDir)
	got, err := LookPath("msb")
	if err != nil {
		t.Fatal(err)
	}
	if got != shim {
		t.Fatalf("LookPath = %q, want shim %q", got, shim)
	}
}

func TestLookPathReturnsExeUnchanged(t *testing.T) {
	exePath := filepath.FromSlash("C:/msb-bin/msb.exe")
	stubLookPath(t, exePath, map[string]bool{}, filepath.FromSlash("C:/msb-bin"))
	got, err := LookPath("msb")
	if err != nil {
		t.Fatal(err)
	}
	if got != exePath {
		t.Fatalf("LookPath = %q, want %q", got, exePath)
	}
}
