package app

import (
	"fmt"
	"os"
	"strings"
)

// Role selects what a process runs. The same code serves a single process (all) or is split across
// processes: http serves the API and the live stream, worker runs the background runtimes.
type Role string

const (
	// RoleAll runs the HTTP API and every background runtime in one process (the default).
	RoleAll Role = "all"
	// RoleHTTP serves the HTTP API and the live notification stream only.
	RoleHTTP Role = "http"
	// RoleWorker runs the background runtimes and a tiny health listener only.
	RoleWorker Role = "worker"
)

// ParseRole validates the value of the ROLE setting. An empty value selects RoleAll.
func ParseRole(raw string) (Role, error) {
	switch v := Role(strings.ToLower(strings.TrimSpace(raw))); v {
	case "":
		return RoleAll, nil
	case RoleAll, RoleHTTP, RoleWorker:
		return v, nil
	default:
		return "", fmt.Errorf("invalid ROLE %q: use all, http or worker", raw)
	}
}

// RoleFromEnv reads and validates the ROLE environment variable.
func RoleFromEnv() (Role, error) { return ParseRole(os.Getenv("ROLE")) }

// ServesHTTP reports whether the role serves the business API.
func (r Role) ServesHTTP() bool { return r == RoleAll || r == RoleHTTP }

// RunsWorkers reports whether the role runs the background runtimes.
func (r Role) RunsWorkers() bool { return r == RoleAll || r == RoleWorker }

// Names of the runtimes. Each one can be selected on its own with RUNTIMES, so a future service binary can start
// exactly one of them. The synchronous runtime is http; every other runtime is asynchronous: it reacts to
// events or jobs and never answers business requests.
const (
	RuntimeHTTP                  = "http"
	RuntimeNotificationsDispatch = "notifications-dispatch"
	RuntimeAudit                 = "audit"
	RuntimeWebhooks              = "webhooks"
	RuntimeAutomation            = "automation"
	RuntimeImports               = "imports"
	RuntimeScheduler             = "scheduler"
)

// Runtimes returns the runtimes a role starts: all is every runtime, http only the API, worker every
// asynchronous runtime.
func (r Role) Runtimes() []string {
	var names []string
	for _, def := range registry {
		if (def.Async && r.RunsWorkers()) || (!def.Async && r.ServesHTTP()) {
			names = append(names, def.Name)
		}
	}
	return names
}

// ParseRuntimes validates a comma separated RUNTIMES list and returns the names in registry order.
// Duplicates are ignored. An empty list is an error.
func ParseRuntimes(raw string) ([]string, error) {
	wanted := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" {
			continue
		}
		if lookupRuntime(name) == nil {
			return nil, fmt.Errorf("invalid RUNTIMES entry %q: valid names are %s", name, strings.Join(allRuntimeNames(), ", "))
		}
		wanted[name] = true
	}
	if len(wanted) == 0 {
		return nil, fmt.Errorf("RUNTIMES is empty: valid names are %s", strings.Join(allRuntimeNames(), ", "))
	}
	var names []string
	for _, def := range registry {
		if wanted[def.Name] {
			names = append(names, def.Name)
		}
	}
	return names, nil
}

// Selection is the set of runtimes one process starts.
type Selection struct {
	Names []string
}

// Has reports whether the selection includes the runtime.
func (s Selection) Has(name string) bool {
	for _, n := range s.Names {
		if n == name {
			return true
		}
	}
	return false
}

// ServesHTTP reports whether the process serves the business API.
func (s Selection) ServesHTTP() bool { return s.Has(RuntimeHTTP) }

// ResolveSelection chooses the runtimes from the settings. A non-empty runtimes list wins over the role;
// otherwise the role decides (empty role is all).
func ResolveSelection(role, runtimes string) (Selection, error) {
	if strings.TrimSpace(runtimes) != "" {
		names, err := ParseRuntimes(runtimes)
		return Selection{Names: names}, err
	}
	r, err := ParseRole(role)
	if err != nil {
		return Selection{}, err
	}
	return Selection{Names: r.Runtimes()}, nil
}

// SelectionFromEnv reads ROLE and RUNTIMES.
func SelectionFromEnv() (Selection, error) {
	return ResolveSelection(os.Getenv("ROLE"), os.Getenv("RUNTIMES"))
}

// WorkerSelectionFromEnv is the selection of the worker binary: RUNTIMES narrows it to some asynchronous
// runtimes, ROLE is ignored, and the http runtime is refused because that binary serves no business API.
func WorkerSelectionFromEnv() (Selection, error) {
	sel, err := ResolveSelection(string(RoleWorker), os.Getenv("RUNTIMES"))
	if err != nil {
		return sel, err
	}
	if sel.ServesHTTP() {
		return Selection{}, fmt.Errorf("the worker binary cannot run the %s runtime: use the api binary", RuntimeHTTP)
	}
	return sel, nil
}
