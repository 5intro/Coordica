package selfupdate

import (
	"errors"
	"path/filepath"
	"strings"
)

// Only redacted process facts are surfaced. No paths, argv, profile contents,
// environment, endpoint, or credentials leave the local inspection.
type MaintenanceProcessStatus struct {
	PID          uint32 `json:"pid"`
	Role         string `json:"role"`
	Installation string `json:"installation"` // same, separate, unknown
	Reason       string `json:"reason"`
}

type maintenanceProcess struct {
	pid, parent uint32
	name        string
}

type maintenanceInventory struct {
	Conflicts   []MaintenanceProcessStatus
	Independent []MaintenanceProcessStatus
}

func oldProcessTree(all []maintenanceProcess, oldPIDs []int) (map[uint32]bool, error) {
	ids := map[uint32]bool{}
	for _, pid := range oldPIDs {
		if pid <= 0 || uint64(pid) > uint64(^uint32(0)) {
			return nil, errors.New("invalid old process identity")
		}
		ids[uint32(pid)] = true
	}
	// Include descendants transitively; snapshot parent PID reuse remains an
	// ambiguous conflict rather than being silently assigned to another tree.
	for changed := true; changed; {
		changed = false
		for _, p := range all {
			if ids[p.parent] && !ids[p.pid] {
				ids[p.pid] = true
				changed = true
			}
		}
	}
	return ids, nil
}

func potentialMaintenanceName(name, targetBase string) bool {
	return strings.EqualFold(name, targetBase) || strings.EqualFold(name, "coordica.exe") || strings.EqualFold(name, "coordica-updater.exe")
}

func maintenanceRole(args []string) string {
	if len(args) > 0 && strings.EqualFold(filepath.Base(args[0]), "coordica-updater.exe") {
		return "supervisor"
	}
	if len(args) < 2 {
		return "unknown"
	}
	switch args[1] {
	case "serve", "runner", "supervise", "maintenance", "mcp":
		return args[1]
	case "center-serve", "host":
		return "host"
	default:
		return "unknown"
	}
}

// Permit only the documented pure chat-profile client grammar. Combined
// bootstrap, interaction, runner-data, Run, or other modes are not proof
// that the process is independent, even when its executable differs.
func standaloneChatProfile(args []string) (string, bool) {
	if len(args) < 3 || args[1] != "mcp" {
		return "", false
	}
	var path string
	if len(args) == 4 && (args[2] == "--chat-profile" || args[2] == "-chat-profile") {
		path = args[3]
	} else if len(args) == 3 {
		for _, prefix := range []string{"--chat-profile=", "-chat-profile="} {
			if strings.HasPrefix(args[2], prefix) {
				path = strings.TrimPrefix(args[2], prefix)
				break
			}
		}
	}
	return path, path != "" && filepath.IsAbs(path) && filepath.Clean(path) == path && !strings.ContainsAny(path, "\x00\r\n")
}

func withinMaintenancePath(dir, path string) bool {
	rel, e := filepath.Rel(dir, path)
	return e == nil && filepath.IsLocal(rel)
}

// Every phase uses the same ownership classifier. Only exact original live
// IDs with the verified handles held by the caller may be present; all
// descendants and any surviving/reused original PID block stopped phases.
func classifyMaintenanceProcesses(all []maintenanceProcess, child, parent, self uint32, live bool, classify func(maintenanceProcess) (MaintenanceProcessStatus, bool)) (maintenanceInventory, error) {
	var out maintenanceInventory
	tree, e := oldProcessTree(all, []int{int(child), int(parent)})
	if e != nil {
		return out, e
	}
	childSeen, parentSeen := false, false
	for _, p := range all {
		if p.pid == child || p.pid == parent {
			if live {
				if p.pid == child {
					childSeen = p.parent == parent
				}
				if p.pid == parent {
					parentSeen = true
				}
				continue
			}
			out.Conflicts = append(out.Conflicts, MaintenanceProcessStatus{p.pid, "original_process", "same", "original_pid_present_or_reused"})
			continue
		}
		if tree[p.pid] {
			out.Conflicts = append(out.Conflicts, MaintenanceProcessStatus{p.pid, "descendant", "same", "original_descendant"})
			continue
		}
		if p.pid == self {
			continue
		}
		v, relevant := classify(p)
		if !relevant {
			continue
		}
		if v.Installation == "separate" && v.Reason == "independent_chat_profile" {
			out.Independent = append(out.Independent, v)
		} else {
			out.Conflicts = append(out.Conflicts, v)
		}
	}
	if live && (!childSeen || !parentSeen) {
		return out, errors.New("original parent-child inventory unavailable")
	}
	if len(out.Conflicts) > 0 {
		return out, errors.New("maintenance process ownership conflict")
	}
	return out, nil
}
