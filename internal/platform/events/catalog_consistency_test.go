package events_test

import (
	"sort"
	"testing"

	auditdomain "github.com/jhonsferg/corelog/internal/audit/domain"
)

// publishedTypes lists every event type a use case writes to the outbox. Keep it in step with the publish calls;
// the consumer checks below fail when a consumer subscribes to a type missing from this list.
var publishedTypes = []string{
	"org.created", "org.updated", "org.deleted",
	"member.added", "member.role_changed", "member.removed",
	"invitation.created", "invitation.resent", "invitation.revoked", "invitation.accepted",
	"project.created", "project.updated", "project.archived", "project.restored", "project.deleted",
	"project.member_added", "project.role_changed",
	"issue.created", "issue.updated", "issue.transitioned", "issue.deleted", "issue.restored",
	"issue.link_added", "issue.link_removed", "issue.worklogged",
	"comment.created", "comment.updated", "comment.mentioned",
	"sprint.started", "sprint.completed",
	"version.released", "import.completed",
	"auth.login", "auth.login_failed", "auth.account_locked", "auth.password_reset_requested", "auth.password_reset",
	"auth.password_changed", "auth.email_verified", "auth.token_created", "auth.token_revoked",
	"user.two_factor_enabled", "user.two_factor_disabled", "user.recovery_codes_regenerated", "user.recovery_code_used",
	"webhook.created", "webhook.updated", "webhook.deleted",
	"automation.rule_created", "automation.rule_updated", "automation.rule_deleted",
	"legal.consent_recorded", "legal.consent_revoked", "legal.document_published",
}

// externalOnly lists types a consumer may subscribe to without any publisher in this process, each with the reason.
// It is empty today: every subscription is backed by a publisher.
var externalOnly = map[string]string{}

// consumedTypes lists the subscriptions of the consumers that are not driven by a table in code. The audit mapper is
// read from its exported rule table in the test below.
var consumedTypes = map[string][]string{
	"notification scheme consumer": {
		"issue.created", "issue.updated", "issue.transitioned", "version.released",
		"sprint.started", "sprint.completed", "issue.worklogged", "comment.updated",
	},
	"mention and reply notices": {"comment.mentioned", "comment.created"},
	"automation engine": {
		"issue.created", "issue.updated", "issue.transitioned", "comment.created", "sprint.started", "sprint.completed",
	},
	"webhook subscriptions": {
		"issue.created", "issue.updated", "issue.transitioned", "issue.deleted", "issue.restored", "comment.created",
		"sprint.started", "sprint.completed", "version.released",
	},
}

// TestEveryConsumedEventTypeHasAPublisher fails when a consumer subscribes to an event type that no use case publishes,
// so a renamed or dropped publisher cannot silently disable a feature again.
func TestEveryConsumedEventTypeHasAPublisher(t *testing.T) {
	published := make(map[string]bool, len(publishedTypes))
	for _, typ := range publishedTypes {
		published[typ] = true
	}

	auditTypes := make([]string, 0, len(auditdomain.DefaultRules))
	for typ := range auditdomain.DefaultRules {
		auditTypes = append(auditTypes, typ)
	}
	sort.Strings(auditTypes)
	consumers := map[string][]string{"audit log": auditTypes}
	for name, types := range consumedTypes {
		consumers[name] = types
	}

	for name, types := range consumers {
		for _, typ := range types {
			if published[typ] {
				continue
			}
			if reason, ok := externalOnly[typ]; ok && reason != "" {
				continue
			}
			t.Errorf("%s subscribes to %q but no use case publishes it", name, typ)
		}
	}
}

// TestExternalOnlyAllowListIsNotStale fails when an allow-list entry is published after all, or has no reason.
func TestExternalOnlyAllowListIsNotStale(t *testing.T) {
	published := make(map[string]bool, len(publishedTypes))
	for _, typ := range publishedTypes {
		published[typ] = true
	}
	for typ, reason := range externalOnly {
		if reason == "" {
			t.Errorf("allow-listed %q has no reason", typ)
		}
		if published[typ] {
			t.Errorf("allow-listed %q is published; remove it from the allow-list", typ)
		}
	}
}
