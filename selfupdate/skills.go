package selfupdate

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/line2222/woodpecker/config"
)

// 发布包内的 skills/ 会随二进制一起下发。Stage 先把它们暂存到二进制同目录的
// woodpecker-skills.new/，Bootstrap 换装成功后由 syncSkills 合并进实际技能目录：
//   - 只覆盖发布包里存在的内置技能目录，用户自建技能保留；
//   - 目标目录可配置（WOODPECKER_SKILL_DIR / config.json skill_dir / 默认 exe/skills），
//     所以不能直接 rename 暂存目录，必须按 config.SkillDir() 解析后逐个复制。
const (
	maxSkillFileSize   = 16 << 20  // 单个 skill 文件上限
	maxSkillsTotalSize = 128 << 20 // 一次同步的 skills 总上限
)

// stagedSkillsDir 返回新版 skills/ 的暂存目录（与二进制同目录，保证失败可整体清理）。
func stagedSkillsDir(p Paths) string {
	return filepath.Join(p.Dir, "woodpecker-skills.new")
}

// extractSkills 从发布包 zip 里取出 "<root>/skills/**" 文件到 dst。
// 返回写入的文件数；发布包里没有 skills/ 时返回 0,nil（兼容旧版发布包）。
func extractSkills(zipPath, dst string) (int, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return 0, fmt.Errorf("打开发布包: %w", err)
	}
	defer zr.Close()

	if err := os.RemoveAll(dst); err != nil {
		return 0, fmt.Errorf("清理旧暂存 skills: %w", err)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return 0, fmt.Errorf("创建暂存 skills 目录: %w", err)
	}

	count := 0
	var total uint64
	for _, entry := range zr.File {
		name := strings.ReplaceAll(entry.Name, "\\", "/")
		parts := strings.Split(path.Clean(name), "/")
		// 发布包结构：woodpecker-<ver>-<os>-<arch>/skills/<skill>/...
		if len(parts) < 3 || parts[0] == "." || parts[0] == ".." || parts[1] != "skills" {
			continue
		}
		relParts := parts[2:]
		bad := false
		for _, seg := range relParts {
			if seg == "" || seg == "." || seg == ".." {
				bad = true
				break
			}
		}
		if bad {
			continue
		}
		target := filepath.Join(append([]string{dst}, relParts...)...)
		if rel, err := filepath.Rel(dst, target); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			continue
		}
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return count, err
			}
			continue
		}
		if entry.FileInfo().Mode()&os.ModeSymlink != 0 {
			continue
		}
		if entry.UncompressedSize64 > maxSkillFileSize {
			return count, fmt.Errorf("发布包内 skill 文件过大: %s (%d bytes)", entry.Name, entry.UncompressedSize64)
		}
		if total+entry.UncompressedSize64 > maxSkillsTotalSize {
			return count, fmt.Errorf("发布包内 skills 总大小超过 %d MiB", maxSkillsTotalSize>>20)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return count, err
		}
		mode := os.FileMode(0o644)
		if entry.FileInfo().Mode()&0o111 != 0 {
			mode = 0o755
		}
		rc, err := entry.Open()
		if err != nil {
			return count, fmt.Errorf("读取 %s: %w", entry.Name, err)
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
		if err != nil {
			rc.Close()
			return count, fmt.Errorf("写出 %s: %w", target, err)
		}
		n, err := io.Copy(f, io.LimitReader(rc, maxSkillFileSize+1))
		closeErr := f.Close()
		rc.Close()
		if err != nil {
			return count, fmt.Errorf("解压 %s: %w", entry.Name, err)
		}
		if closeErr != nil {
			return count, closeErr
		}
		if n > maxSkillFileSize {
			return count, fmt.Errorf("发布包内 skill 文件过大: %s", entry.Name)
		}
		total += uint64(n)
		count++
	}
	if count == 0 {
		_ = os.RemoveAll(dst)
		return 0, nil
	}
	return count, nil
}

// syncSkills 把暂存的 skills/ 合并进实际技能目录（只替换发布包内的同名技能目录）。
func syncSkills(p Paths) error {
	staged := stagedSkillsDir(p)
	entries, err := os.ReadDir(staged)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	target := config.SkillDir()
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	updated := 0
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		name := e.Name()
		tmp := filepath.Join(target, "."+name+".update")
		_ = os.RemoveAll(tmp)
		if err := copyTree(filepath.Join(staged, name), tmp); err != nil {
			_ = os.RemoveAll(tmp)
			return fmt.Errorf("同步 skill %s: %w", name, err)
		}
		dst := filepath.Join(target, name)
		if err := os.RemoveAll(dst); err != nil {
			_ = os.RemoveAll(tmp)
			return fmt.Errorf("替换 skill %s: %w", name, err)
		}
		if err := os.Rename(tmp, dst); err != nil {
			return fmt.Errorf("启用 skill %s: %w", name, err)
		}
		updated++
	}
	_ = os.RemoveAll(staged)
	if updated > 0 {
		log.Printf("[update] 已同步 %d 个内置 skill 到 %s", updated, target)
	}
	return nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		f, err := os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, in); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	})
}
