package retention

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jhonsferg/corelog/internal/platform/clock"
	"github.com/jhonsferg/corelog/internal/platform/jobs"
)

func (f *fixture) lifecycleWith(disabled string, dir string) *Lifecycle {
	return NewLifecycle(f.db, clock.NewFixed(now), Options{
		AttachmentsDir: dir, DeleteOrphans: true, DisabledRules: jobs.ParseNames(disabled),
	})
}

func (f *fixture) hasCount(rep Report, name string) bool {
	for _, c := range rep.Counts {
		if c.Name == name {
			return true
		}
	}
	return false
}

func TestDisabledPruneRuleIsSkippedAndTheOthersRun(t *testing.T) {
	f := newFixture(t)
	f.exec(`INSERT INTO login_fingerprints (user_id, fingerprint, first_seen_at, last_seen_at) VALUES ($1, repeat('a', 64), $2, $2)`, f.user, ago(100))
	f.exec(`INSERT INTO user_sessions (id, user_id, created_at, last_seen_at, expires_at, revoked_at) VALUES ($1, $2, $3, $3, $4, NULL)`,
		uuid.New(), f.user, ago(60), ago(20))

	rep, err := f.lifecycleWith("sessions", "").Prune(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.count("user_sessions") != 1 {
		t.Fatal("the disabled sessions rule removed rows")
	}
	if f.hasCount(rep, "sessions") {
		t.Fatalf("a disabled rule must not appear in the report: %+v", rep.Counts)
	}
	if f.removed(rep, "login_fingerprints") != 1 {
		t.Fatalf("the other prune rules must still run: %+v", rep.Counts)
	}
}

func TestDisabledSoftDeletedTableIsSkippedAndTheOthersRun(t *testing.T) {
	f := newFixture(t)
	project := f.project("RUL", 0)
	f.label(project, "old", 40)
	f.exec(`INSERT INTO notes (owner_id, title, deleted_at) VALUES ($1, 'old', $2)`, f.user, ago(40))

	rep, err := f.lifecycleWith("soft_deleted_labels", "").PurgeSoftDeleted(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.count("labels") != 1 {
		t.Fatal("the disabled labels rule removed rows")
	}
	if f.removed(rep, "notes") != 1 {
		t.Fatalf("notes must still be purged: %+v", rep.Counts)
	}
}

func TestDisabledAttachmentRuleKeepsRowsAndFiles(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	issue := f.issue(f.project("ATT", 0), 1, 0)
	key := f.attachment(issue, 40, dir)

	rep, err := f.lifecycleWith("soft_deleted_attachments", dir).PurgeSoftDeleted(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.count("attachments") != 1 {
		t.Fatal("the disabled attachments rule removed the row")
	}
	if _, err := os.Stat(filepath.Join(dir, key.String())); err != nil {
		t.Fatalf("the disabled attachments rule removed the file: %v", err)
	}
	if f.hasCount(rep, "attachments") || f.hasCount(rep, "attachment_files") {
		t.Fatalf("a disabled rule must not appear in the report: %+v", rep.Counts)
	}
}

func TestDisabledOrphanRuleLeavesFilesAlone(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	orphan := uuid.New().String()
	path := filepath.Join(dir, orphan)
	if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-72 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}

	rep, err := f.lifecycleWith(RuleOrphanFiles, dir).CheckOrphanFiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the disabled orphan rule touched the file: %v", err)
	}
	if len(rep.Counts) != 0 {
		t.Fatalf("a disabled rule must not report counts: %+v", rep.Counts)
	}
}

func TestDisabledPurgerRuleKeepsIssuesOrProjects(t *testing.T) {
	f := newFixture(t)
	project := f.project("PUR", 0)
	f.issue(project, 1, 40)
	f.project("OLD", 40)
	purger := NewPurger(f.db, clock.NewFixed(now), 30*24*time.Hour, false).WithDisabledRules(jobs.ParseNames(RuleSoftDeletedIssues))
	res, err := purger.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.count("issues") != 1 || res.IssuesFound != 0 {
		t.Fatalf("the disabled issues rule touched issues: %+v", res)
	}
	if res.ProjectsPurged != 1 || f.count("projects") != 1 {
		t.Fatalf("projects must still be purged: %+v", res)
	}

	f = newFixture(t)
	f.project("OLD", 40)
	purger = NewPurger(f.db, clock.NewFixed(now), 30*24*time.Hour, false).WithDisabledRules(jobs.ParseNames(RuleSoftDeletedProjects))
	if res, err = purger.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.count("projects") != 1 || res.ProjectsFound != 0 {
		t.Fatalf("the disabled projects rule touched projects: %+v", res)
	}
}

// The advisory lock keys are shared with other services and must not change when rules are switched.
func TestLockKeysAndRuleNamesAreStable(t *testing.T) {
	if lockSoftDeleted != 0x636c726574_01 || lockHousekeep != 0x636c726574_02 || lockOrphans != 0x636c726574_03 {
		t.Fatal("advisory lock keys changed")
	}
	for _, name := range []string{
		"soft_deleted_attachments", "soft_deleted_issues", "soft_deleted_projects", "soft_deleted_labels",
		"login_fingerprints", "password_reset_tokens", "email_verification_tokens", "sessions", "invitations",
		"read_notifications", "orphan_files",
	} {
		if !slices.Contains(RuleNames(), name) {
			t.Errorf("RuleNames misses %s", name)
		}
	}
}
