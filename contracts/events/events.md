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
| `project.archived` | project | `{key, name}` |
| `project.restored` | project | `{key, name}` |
| `project.deleted` | project | `{key, name}` |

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
| Audit log (`internal/audit`) | most types published above (those with a mapping rule; unknown types are ignored), each turned into a Spanish summary; also maps `project.created`, `project.updated`, `project.member_added`, `project.role_changed`, `auth.2fa_enabled`, `sprint.started`, `sprint.completed` |
| Notification schemes | `issue.created`, `issue.updated`, `issue.transitioned` (also derives a resolved notice when `to_category` is `done`), `version.released`, `sprint.started`, `sprint.completed`, `worklog.logged`, `comment.updated` |
| Mention and reply notices | `comment.mentioned`, `comment.created` |
| Webhooks | all events, filtered by subscription; a webhook can subscribe to `issue.created`, `issue.updated`, `issue.transitioned`, `issue.deleted`, `issue.restored`, `comment.created`, `sprint.started`, `sprint.completed`, `version.released` or `*`; the subscription test event is `ping` |
| Automation engine | triggers on `issue.created`, `issue.updated`, `issue.transitioned`, `comment.created`, `sprint.started`, `sprint.completed` |

## Known gaps found while building this catalogue

- `sprint.started` and `sprint.completed` are consumed (audit, notifications, webhooks, automation) but no code publishes them.
- `worklog.logged` and `comment.updated` are consumed by the notification schemes but not published; the worklog
  service publishes `issue.worklogged` instead.
- `project.created`, `project.updated`, `project.member_added`, `project.role_changed` and `auth.2fa_enabled` have an audit
  mapping but no producer (two-factor events are published as `user.two_factor_*`).
- `auth.token_created` and `auth.token_revoked` carry an `api_token` aggregate even though they use the `auth.` prefix.

Resolve these before a new service relies on them: either publish the missing events or drop the dead consumers.

## Typed events (protobuf)

| Message | File | Used as |
| --- | --- | --- |
| `SessionRevoked` | `proto/corelog/events/v1/session.proto` | new event for revoked sessions; envelope `type` is `session.revoked`, `payload_content_type` is `application/x-protobuf; type=corelog.events.v1.SessionRevoked` |

Sessions are not published to the outbox yet: today a revocation reaches realtime clients through an in-process
signal (`session_revoked`, `sessions_revoked_except`) that is not part of this catalogue.
