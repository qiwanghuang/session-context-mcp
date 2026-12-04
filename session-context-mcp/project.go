package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

type projectInfo struct {
	id, name, path string
	confirmed      bool
}

// projectFor 解析 .git 和 commondir，以本地仓库身份合并 worktree，不运行仓库脚本。
func projectFor(directory, owner string) projectInfo {
	for _, candidate := range []string{directory, owner} {
		if candidate == "" {
			continue
		}
		abs, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		for root := abs; ; root = filepath.Dir(root) {
			git := filepath.Join(root, ".git")
			info, err := os.Stat(git)
			if err == nil {
				if !info.IsDir() {
					b, e := os.ReadFile(git)
					if e != nil {
						break
					}
					v := strings.TrimSpace(string(b))
					if !strings.HasPrefix(v, "gitdir:") {
						break
					}
					git = strings.TrimSpace(strings.TrimPrefix(v, "gitdir:"))
					if !filepath.IsAbs(git) {
						git = filepath.Join(root, git)
					}
				}
				if b, e := os.ReadFile(filepath.Join(git, "commondir")); e == nil {
					common := strings.TrimSpace(string(b))
					if !filepath.IsAbs(common) {
						common = filepath.Join(git, common)
					}
					git = common
				}
				git, e := filepath.EvalSymlinks(git)
				if e != nil {
					break
				}
				if _, e := os.Stat(filepath.Join(git, "HEAD")); e != nil {
					break
				}
				projectRoot := filepath.Dir(git)
				if filepath.Base(git) != ".git" {
					projectRoot = root
				}
				return projectInfo{id: identity("git", git), name: filepath.Base(projectRoot), path: projectRoot, confirmed: true}
			}
			if filepath.Dir(root) == root {
				break
			}
		}
	}
	path := directory
	if path == "" {
		path = owner
	}
	if path == "" {
		path = "unknown"
	}
	return projectInfo{id: identity("path", path), name: filepath.Base(path), path: path, confirmed: false}
}

// identity 为规范身份生成短 ID，避免用目录末段或远端 URL 错合并仓库。
func identity(kind, value string) string {
	sum := sha256.Sum256([]byte(value))
	return kind + ":" + hex.EncodeToString(sum[:12])
}

// assignProjects 在一次列表查询内复用解析结果，同时保留每个会话的实际目录。
func assignProjects(items []session) {
	cache := map[string]projectInfo{}
	for i := range items {
		s := &items[i]
		key := s.Directory + "\x00" + s.ownerPath
		p, ok := cache[key]
		if !ok {
			p = projectFor(s.Directory, s.ownerPath)
			cache[key] = p
		}
		s.Project = p.name
		s.ProjectID = p.id
		s.ProjectPath = p.path
		s.ProjectConfirmed = p.confirmed
	}
}
