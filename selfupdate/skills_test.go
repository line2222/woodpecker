package selfupdate

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestZip(t *testing.T, zipPath string, files map[string]string) {
	t.Helper()
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestExtractSkills(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "release.zip")
	writeTestZip(t, zipPath, map[string]string{
		"woodpecker-0.3.23-linux-amd64/woodpecker":                            "bin",
		"woodpecker-0.3.23-linux-amd64/skills/miniprogram-recon/SKILL.md":     "skill-a",
		"woodpecker-0.3.23-linux-amd64/skills/miniprogram-recon/scripts/x.py": "print(1)",
		"woodpecker-0.3.23-linux-amd64/README.md":                             "readme",
		"woodpecker-0.3.23-linux-amd64/skills/../../evil.txt":                 "evil", // traversal → skip
	})
	dst := filepath.Join(dir, "staged")
	n, err := extractSkills(zipPath, dst)
	if err != nil {
		t.Fatalf("extractSkills: %v", err)
	}
	if n != 2 {
		t.Fatalf("extracted %d files, want 2", n)
	}
	if got := readAll(t, filepath.Join(dst, "miniprogram-recon", "SKILL.md")); got != "skill-a" {
		t.Fatalf("SKILL.md = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err == nil {
		t.Fatal("zip traversal entry should not be extracted")
	}
	if _, err := os.Stat(filepath.Join(dst, "evil.txt")); err == nil {
		t.Fatal("zip traversal entry should not appear under staged dir")
	}
}

func TestExtractSkillsNoSkillsDirIsNoop(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "release.zip")
	writeTestZip(t, zipPath, map[string]string{
		"woodpecker-0.3.23-linux-amd64/woodpecker": "bin",
	})
	dst := filepath.Join(dir, "staged")
	n, err := extractSkills(zipPath, dst)
	if err != nil || n != 0 {
		t.Fatalf("extractSkills = %d, %v; want 0, nil", n, err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("staged dir should be removed when zip has no skills, stat err=%v", err)
	}
}

func TestSyncSkillsMergesWithoutTouchingCustomSkills(t *testing.T) {
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	skillDir := filepath.Join(root, "skills")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WOODPECKER_SKILL_DIR", skillDir)

	// 现有技能目录：一个内置旧版 + 一个用户自建。
	if err := os.MkdirAll(filepath.Join(skillDir, "api-recon"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(skillDir, "api-recon", "SKILL.md"), []byte("old"), 0o644)
	if err := os.MkdirAll(filepath.Join(skillDir, "my-custom"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(skillDir, "my-custom", "SKILL.md"), []byte("mine"), 0o644)

	// 模拟 Stage 暂存的新版 skills。
	p := Paths{Dir: binDir}
	staged := stagedSkillsDir(p)
	if err := os.MkdirAll(filepath.Join(staged, "api-recon", "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(staged, "api-recon", "SKILL.md"), []byte("new"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "api-recon", "scripts", "tool.py"), []byte("print(1)"), 0o644)
	if err := os.MkdirAll(filepath.Join(staged, "miniprogram-recon"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(staged, "miniprogram-recon", "SKILL.md"), []byte("mp"), 0o644)

	if err := syncSkills(p); err != nil {
		t.Fatalf("syncSkills: %v", err)
	}
	if got := readAll(t, filepath.Join(skillDir, "api-recon", "SKILL.md")); got != "new" {
		t.Fatalf("bundled skill not updated: %q", got)
	}
	if got := readAll(t, filepath.Join(skillDir, "api-recon", "scripts", "tool.py")); !strings.Contains(got, "print(1)") {
		t.Fatalf("bundled script missing: %q", got)
	}
	if got := readAll(t, filepath.Join(skillDir, "miniprogram-recon", "SKILL.md")); got != "mp" {
		t.Fatalf("new skill missing: %q", got)
	}
	if got := readAll(t, filepath.Join(skillDir, "my-custom", "SKILL.md")); got != "mine" {
		t.Fatalf("custom skill touched: %q", got)
	}
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatalf("staged skills dir should be cleaned after sync, err=%v", err)
	}
}

func TestSyncSkillsNoStagedIsNoop(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WOODPECKER_SKILL_DIR", filepath.Join(root, "skills"))
	if err := syncSkills(Paths{Dir: filepath.Join(root, "bin")}); err != nil {
		t.Fatalf("syncSkills without staged dir = %v, want nil", err)
	}
}
