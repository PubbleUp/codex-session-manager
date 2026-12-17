package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlock/codex-session-manager/internal/config"
	"github.com/sunlock/codex-session-manager/internal/domain"
)

func TestFindVisibleSessionPrefersVisibleRecord(t *testing.T) {
	id := "019ebb10-7a0e-7d70-95e8-c020b75687d8"
	sessions := []domain.SessionRecord{
		{ID: id, Status: domain.SessionStatusRecoverable, Source: domain.SessionSourceBackup, FilePath: "backup"},
		{ID: id, Status: domain.SessionStatusRemoved, Source: domain.SessionSourceRemoved, FilePath: "removed"},
		{ID: id, Status: domain.SessionStatusVisible, Source: domain.SessionSourceVisible, FilePath: "visible"},
	}

	session, ok := FindVisibleSession(sessions, id[:8])
	if !ok {
		t.Fatal("expected visible session")
	}
	if session.FilePath != "visible" {
		t.Fatalf("expected visible record, got %s", session.FilePath)
	}
}

func TestRemoveInvisibleSessionDoesNotRemoveVisibleSameID(t *testing.T) {
	root := t.TempDir()
	sessionID := "019ebb10-7a0e-7d70-95e8-c020b75687d8"
	codexHome := filepath.Join(root, ".codex")
	oldHome := filepath.Join(root, ".codex-old")
	backupDir := filepath.Join(root, "tool", "backups")
	removedDir := filepath.Join(root, "tool", "removed")
	toolHome := filepath.Join(root, "tool")
	visiblePath := filepath.Join(codexHome, "sessions", "2026", "06", "12", "rollout-2026-06-12T17-01-19-"+sessionID+".jsonl")
	invisiblePath := filepath.Join(oldHome, "sessions", "2026", "06", "12", "rollout-2026-06-12T17-01-19-"+sessionID+".jsonl")
	writeAppSessionFile(t, visiblePath, sessionID, "/tmp/project")
	writeAppSessionFile(t, invisiblePath, sessionID, "/tmp/project")
	a := App{Config: config.Config{
		CodexHome:                 codexHome,
		ToolHome:                  toolHome,
		BackupDir:                 backupDir,
		RemovedDir:                removedDir,
		OldCodexHomes:             []string{oldHome},
		RequireBackupBeforeRemove: true,
	}}
	session := domain.SessionRecord{
		ID:        sessionID,
		CWD:       "/tmp/project",
		FilePath:  invisiblePath,
		Source:    domain.SessionSourceOldHome,
		Status:    domain.SessionStatusRecoverable,
		CodexHome: oldHome,
	}

	result, err := a.RemoveSession(session)
	if err != nil {
		t.Fatal(err)
	}
	if result.Target != filepath.Join(removedDir, sessionID, "session.jsonl") {
		t.Fatalf("expected invisible session moved to removed dir, got %s", result.Target)
	}
	if _, err := os.Stat(visiblePath); err != nil {
		t.Fatalf("expected visible same-id session kept, stat err=%v", err)
	}
	if _, err := os.Stat(invisiblePath); !os.IsNotExist(err) {
		t.Fatalf("expected invisible source moved, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(backupDir, sessionID)); !os.IsNotExist(err) {
		t.Fatalf("expected no backup record created, stat err=%v", err)
	}
	if entries, err := os.ReadDir(removedDir); err != nil || len(entries) != 1 {
		t.Fatalf("expected exactly one removed record, entries=%v err=%v", entries, err)
	}
}

func writeAppSessionFile(t *testing.T, path string, sessionID string, cwd string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	content := `{"timestamp":"2026-06-12T17:01:19+08:00","type":"session_meta","payload":{"id":"` + sessionID + `","timestamp":"2026-06-12T17:01:19+08:00","cwd":"` + cwd + `","originator":"codex_cli_rs","cli_version":"0.136.0","source":"cli","model_provider":"openai"}}
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBatchDeletionRecoveryAndPurge(t *testing.T) {
	root := t.TempDir()
	cfg := config.Config{CodexHome: filepath.Join(root, "codex"), ToolHome: root, BackupDir: filepath.Join(root, "backups"), RemovedDir: filepath.Join(root, "removed"), IncludeArchived: true, IncludeBackups: true, IncludeRemoved: true, RequireBackupBeforeRemove: true}
	a := App{Config: cfg}
	ids := []string{"12345678-0000-0000-0000-000000000001", "12345678-0000-0000-0000-000000000002", "12345678-0000-0000-0000-000000000003", "12345678-0000-0000-0000-000000000004"}
	t.Setenv("CODEX_THREAD_ID", ids[1])
	for i, id := range ids {
		dir := "sessions"
		if i == 3 {
			dir = "archived_sessions"
		}
		writeAppSessionFile(t, filepath.Join(cfg.CodexHome, dir, id+".jsonl"), id, root)
	}
	if err := os.MkdirAll(cfg.BackupDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.BackupDir, ids[2]), []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	scan := func() domain.Inventory {
		inv, err := a.Scan()
		if err != nil {
			t.Fatal(err)
		}
		return inv
	}
	result := a.ExecuteDeletion(PlanDeletion(scan().Sessions, false))
	if !strings.HasPrefix(result, "成功 2  失败 1  跳过 1") {
		t.Fatal(result)
	}
	for _, id := range ids[1:3] {
		if _, err := os.Stat(filepath.Join(cfg.CodexHome, "sessions", id+".jsonl")); err != nil {
			t.Fatal(err)
		}
	}
	inv := scan()
	if len(inv.Sessions) != 5 || inv.Projects[0].TotalSessions != 4 {
		t.Fatalf("wrong counts %+v", inv.Projects)
	}
	for _, s := range domain.ListedSessions(inv.Sessions) {
		if s.ID == ids[0] {
			if s.Source != domain.SessionSourceRemoved {
				t.Fatal(s.Source)
			}
			if _, err := a.RestoreSession(s); err != nil {
				t.Fatal(err)
			}
		}
	}
	plan := PlanDeletion(scan().Sessions, true)
	if plan.Count() != 1 {
		t.Fatal(plan.Count())
	}
	if result := a.ExecuteDeletion(plan); !strings.HasPrefix(result, "成功 1") {
		t.Fatal(result)
	}
	if _, err := os.Stat(filepath.Join(cfg.BackupDir, ids[0], "session.jsonl")); err != nil {
		t.Fatal(err)
	}
	if plan := PlanDeletion(scan().Sessions, true); plan.Count() != 0 {
		t.Fatal("trash still populated")
	}
}
