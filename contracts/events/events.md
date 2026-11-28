# Event catalogue

Domain events written to the `domain_events` outbox table by the Go monolith. This catalogue was built from the
code that publishes and consumes them; keep it in sync when an event is added or changed.

## Mapping from the outbox row to the envelope

| Outbox field (`events.Event`) | Envelope field (`EventEnvelope`) |
| --- | --- |
| `ID` (bigint) | `id` (decimal string until events carry a UUID) |
| `Type` | `type` |
| `EntityType` | `aggregate_type` |
| `EntityID` | `aggregate_id` |
| `OrgID` | `organization_id` |
| `ActorID` | `actor_id` |
| `CreatedAt` | `occurred_at` |
| `Payload` (JSON object) | `payload` with `payload_content_type = "application/json"` |
| `ProjectID` | inside the payload when a service needs it (not an envelope field yet) |

`schema_version` is 1 for every event below. Fields marked with `?` are optional in the payload.
`actor` is the user in `actor_id`; events without an actor are system events.

## Events published today

Aggregate is the `EntityType` (`aggregate_type`). Payloads are JSON objects.

### Organization and membership (producer: organization service)

| Type | Aggregate | Payload |
| --- | --- | --- |
| `org.created` | organization | `{slug, name}` |
| `org.updated` | organization | `{slug}` |
| `org.deleted` | organization | `{slug}` |
| `member.added` | organization_member | `{role}` |
| `member.role_changed` | organization_member | `{old_role, new_role}` |
| `member.removed` | organization_member | `{role, reason}` (`reason` is `removed` or `left`) |
| `invitation.created` | invitation | `{email, role}` |
| `invitation.resent` | invitation | `{email}` |
| `invitation.revoked` | invitation | `{email, reason}` (`reason` is `revoked` or `expired`) |
| `invitation.accepted` | invitation | `{email, role}` |

### Projects (producer: project service)

| Type | Aggregate | Payload |
| --- | --- | --- |
| `project.created` | project | `{key, name}` (published after the project and its creator membership are stored) |
| `project.updated` | project | `{key, name}` |
| `project.archived` | project | `{key, name}` |
| `project.restored` | project | `{key, name}` |
| `project.deleted` | project | `{key, name}` |
| `project.member_added` | project | `{key, name, user_id, role}` |
| `project.role_changed` | project | `{key, name, user_id, role}` (`role` is the new role) |

### Sprints (producer: sprint service)

| Type | Aggregate | Payload |
| --- | --- | --- |
| `sprint.started` | sprint | `{sprint_id, name}` |
| `sprint.completed` | sprint | `{sprint_id, name}` |

### Issues, comments, worklogs and releases

| Type | Aggregate | Payload | Producer |
| --- | --- | --- | --- |
| `issue.created` | issue | `{issue_id, key}` | issue service (create, clone) |
| `issue.updated` | issue | `{issue_id, key, batch_id, changes: [{field, from, to}]}` | issue service |
| `issue.transitioned` | issue | `{issue_id, key, batch_id, transition_id, transition, from_status_id, from_status, to_status_id, to_status, to_category, post_function_events?}` | issue service |
| `issue.deleted` | issue | `{issue_id, key}` | issue service |
| `issue.restored` | issue | `{issue_id, key}` | issue service |
| `issue.link_added` | issue (source) | `{link_id, kind, source_issue_id, target_issue_id}` | issue service |
| `issue.link_removed` | issue (source) | `{link_id, kind, source_issue_id, target_issue_id}` | issue service |
| `issue.worklogged` | issue | `{worklog_id, time_spent_seconds}` | worklog service |
| `comment.created` | comment | `{comment_id, issue_id, issue_key, reply_to_user_id?}` (published for replies only) | issue comment service |
| `comment.updated` | comment | `{comment_id, issue_id, issue_key}` (published only when the body changes) | issue comment service |
| `comment.mentioned` | comment | `{comment_id, issue_id, issue_key, user_ids: [uuid]}` | issue comment service |
| `version.released` | version | `{version_id, name, release_date, moved_issues, unresolved_issues, next_version_id?}` | release service |
| `import.completed` | import_job | `{created, errors, total}` (not published for dry runs) | import/export service |

### Accounts and security (producers: user and api token services)

| Type | Aggregate | Payload |
| --- | --- | --- |
| `auth.login` | user | `{actor_name?}` |
| `auth.login_failed` | user | `{actor_name?}` (no actor: the attempt may target an unknown address) |
| `auth.account_locked` | user | `{actor_name?}` |
| `auth.password_reset_requested` | user | `{}` |
| `auth.password_reset` | user | `{}` |
| `auth.password_changed` | user | `{}` |
| `auth.email_verified` | user | `{}` |
| `auth.token_created` | api_token | `{token_id, name, prefix, scopes: [string]}` (never the token) |
| `auth.token_revoked` | api_token | `{token_id, name, prefix, scopes: [string]}` |
| `user.two_factor_enabled` | user | `{recovery_codes}` (count) |
| `user.two_factor_disabled` | user | none |
| `user.recovery_codes_regenerated` | user | `{recovery_codes}` (count) |
| `user.recovery_code_used` | user | none |

### Integrations, automation and legal

| Type | Aggregate | Payload | Producer |
| --- | --- | --- | --- |
| `webhook.created` | webhook | `{name, url}` | webhook service |
| `webhook.updated` | webhook | `{name, url}` | webhook service |
| `webhook.deleted` | webhook | `{name, url}` | webhook service |
| `automation.rule_created` | automation_rule | `{name}` | automation service |
| `automation.rule_updated` | automation_rule | `{name}` | automation service |
| `automation.rule_deleted` | automation_rule | `{name}` | automation service |
| `legal.consent_recorded` | user_consent | `{source, documents}` | legal service |
| `legal.consent_revoked` | user_consent | `{slug}` | legal service |
| `legal.document_published` | legal_document | `{slug, version, required}` | legal service |

## Consumers

| Consumer | Event types it reads |
| --- | --- |
| Audit log (`internal/audit`) | every type published above that has a mapping rule (unknown types are ignored), each turned into a Spanish summary |
| Notification schemes | `issue.created`, `issue.updated`, `issue.transitioned` (also derives a resolved notice when `to_category` is `done`), `version.released`, `sprint.started`, `sprint.completed`, `issue.worklogged`, `comment.updated` |
| Mention and reply notices | `comment.mentioned`, `comment.created` |
| Webhooks | all events, filtered by subscription; a webhook can subscribe to `issue.created`, `issue.updated`, `issue.transitioned`, `issue.deleted`, `issue.restored`, `comment.created`, `sprint.started`, `sprint.completed`, `version.released` or `*`; the subscription test event is `ping` |
| Automation engine | triggers on `issue.created`, `issue.updated`, `issue.transitioned`, `comment.created`, `sprint.started`, `sprint.completed` |

## Open notes

- The sprint service publishes `sprint.started` and `sprint.completed` only when the composition root connects a
  publisher with `sprint.Module.WithEvents`. Until that wiring is in place, starting or completing a sprint publishes
  nothing.
- Project creation publishes `project.created` after the creation transaction commits, because the repository creates
  the project with its members in its own transaction. A failure between the two leaves a project without its event.
- `project.member_added` and `project.role_changed` carry the user id, not a name, so the audit summary names the
  member generically.
- `auth.token_created` and `auth.token_revoked` carry an `api_token` aggregate even though they use the `auth.` prefix.

The test `internal/platform/events/catalog_consistency_test.go` fails when a consumer subscribes to a type that is not in
its published list. Add a type to the allow-list only with a reason, for types consumed from outside this process.

## Typed events (protobuf)

| Message | File | Used as |
| --- | --- | --- |
| `SessionRevoked` | `proto/corelog/events/v1/session.proto` | new event for revoked sessions; envelope `type` is `session.revoked`, `payload_content_type` is `application/x-protobuf; type=corelog.events.v1.SessionRevoked` |

Sessions are not published to the outbox yet: today a revocation reaches realtime clients through an in-process
signal (`session_revoked`, `sessions_revoked_except`) that is not part of this catalogue.
