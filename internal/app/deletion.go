package app

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/sunlock/codex-session-manager/internal/codex"
	"github.com/sunlock/codex-session-manager/internal/domain"
	"github.com/sunlock/codex-session-manager/internal/fsutil"
)

// DeletionPlan captures the exact files covered by a confirmation.
type DeletionPlan struct {
	groups [][]domain.SessionRecord
	purge  bool
}

// PlanDeletion groups recovery copies by project and full session ID.
func PlanDeletion(records []domain.SessionRecord, purge bool) DeletionPlan {
	plan := DeletionPlan{purge: purge}
	type key struct{ project, id string }
	live := make(map[key]bool)
	for _, s := range records {
		if !s.IsManaged() {
			live[key{s.CWD, s.ID}] = true
		}
	}
	indices := make(map[key]int)
	for _, s := range records {
		k := key{s.CWD, s.ID}
		if s.IsManaged() != purge || (s.Source == domain.SessionSourceBackup && live[k]) {
			continue
		}
		if i, ok := indices[k]; ok {
			plan.groups[i] = append(plan.groups[i], s)
		} else {
			indices[k] = len(plan.groups)
			plan.groups = append(plan.groups, []domain.SessionRecord{s})
		}
	}
	return plan
}

// Count returns the number of logical sessions in the plan.
func (p DeletionPlan) Count() int { return len(p.groups) }

// ExecuteDeletion processes confirmed sessions independently and reports partial failures.
func (a App) ExecuteDeletion(plan DeletionPlan) string {
	current := os.Getenv("CODEX_THREAD_ID")
	success, failed, skipped := 0, 0, 0
	firstError := ""
	for _, group := range plan.groups {
		if group[0].ID == current {
			skipped++
			continue
		}
		if err := a.deleteGroup(group, plan.purge); err != nil {
			failed++
			if firstError == "" {
				firstError = "  " + err.Error()
			}
			continue
		}
		success++
	}
	return fmt.Sprintf("成功 %d  失败 %d  跳过 %d%s", success, failed, skipped, firstError)
}

func (a App) deleteGroup(group []domain.SessionRecord, purge bool) error {
	cfg := a.Config
	for _, s := range group {
		if s.ID == "" || s.ID == "." || s.ID == ".." || filepath.Base(s.ID) != s.ID || s.IsManaged() != purge {
			return fmt.Errorf("无效会话路径")
		}
		source, _, _, home := codex.ClassifySource(s.FilePath, cfg.CodexHome, cfg.BackupDir, cfg.RemovedDir, cfg.OldCodexHomes)
		if source == domain.SessionSourceVisible && s.Source == domain.SessionSourceInactive {
			source = s.Source
		}
		if source != s.Source || (!purge && home == "") || fsutil.NormalizePath(s.FilePath) != s.FilePath {
			return fmt.Errorf("会话路径已变化 %s", s.ID)
		}
		sha, err := fsutil.SHA256File(s.FilePath)
		if err != nil {
			return err
		}
		if sha != s.SHA256 {
			return fmt.Errorf("会话已变化 %s", s.ID)
		}
		if !purge {
			for _, root := range []string{cfg.BackupDir, cfg.RemovedDir} {
				dir := filepath.Join(root, s.ID)
				if root == "" || fsutil.DirExists(dir) && fsutil.NormalizePath(dir) != filepath.Join(fsutil.NormalizePath(root), s.ID) {
					return fmt.Errorf("存储路径无效 %s", s.ID)
				}
			}
		}
	}
	for _, s := range group {
		if _, err := a.RemoveSession(s); err != nil {
			return err
		}
	}
	return nil
}
