package app

import (
	"context"
	"log/slog"
	"os"
	"slices"

	"github.com/jmoiron/sqlx"

	"github.com/jhonsferg/corelog/internal/platform/config"
	"github.com/jhonsferg/corelog/internal/platform/jobs"
	"github.com/jhonsferg/corelog/internal/platform/retention"
)

// jobRuleNames lists the rules of the multi-rule jobs outside the retention package. Together with
// retention.RuleNames they are the names RETENTION_DISABLED_RULES accepts.
var jobRuleNames = []string{
	"notification_deliveries", "scheduler_runs",
	"auth_lockouts", "password_reset_tokens", "email_verification_tokens",
	"audit",
}

// startJobs runs the job scheduler (one leader across API instances) until ctx is done. Jobs come from the
// registrars added with registerJobs. JOBS_ENABLED=false turns every job off. SCHEDULER_DISABLED_JOBS skips
// single jobs and RETENTION_DISABLED_RULES skips single rules of the multi-rule jobs; both are empty by default.
func startJobs(ctx context.Context, cfg *config.Config, db, sessionDB *sqlx.DB, log *slog.Logger) {
	if !jobs.Enabled() {
		log.Info("background jobs disabled (JOBS_ENABLED=false)")
		return
	}
	disabledJobs := jobs.ParseNames(os.Getenv("SCHEDULER_DISABLED_JOBS"))
	disabledRules := jobs.ParseNames(os.Getenv("RETENTION_DISABLED_RULES"))
	warnUnknownRules(disabledRules, log)
	if len(disabledRules) > 0 {
		log.Info("job rules disabled by RETENTION_DISABLED_RULES", "rules", disabledRules.Sorted())
	}
	scheduler := jobs.NewScheduler(db, log).WithLeaderDB(sessionDB).WithDisabledJobs(disabledJobs)
	deps := jobDeps{Cfg: cfg, DB: db, SessionDB: sessionDB, Log: log, DisabledRules: disabledRules}
	for _, register := range jobRegistrars {
		register(scheduler, deps)
	}
	scheduler.Start(ctx)
	<-ctx.Done()
	scheduler.Stop()
}

// warnUnknownRules logs the names of RETENTION_DISABLED_RULES that match no rule, so a typo does not leave a
// rule running while the operator believes it is off.
func warnUnknownRules(disabled jobs.NameSet, log *slog.Logger) {
	known := append(retention.RuleNames(), jobRuleNames...)
	for _, name := range disabled.Sorted() {
		if !slices.Contains(known, name) {
			log.Warn("RETENTION_DISABLED_RULES names an unknown rule", "rule", name)
		}
	}
}
