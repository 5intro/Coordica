package agent

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Discover probes registered local tools only. Per-tool deadlines avoid a
// stalled tool consuming later healthy installations.
func (r *Registry) Discover(ctx context.Context, executables map[string]string) []Capability {
	return r.DiscoverExcept(ctx, executables, "")
}

// DiscoverExcept allows the Runner to avoid probing a tool while it has
// running or unresolved work. A skipped tool is omitted, not disabled.
func (r *Registry) DiscoverExcept(ctx context.Context, executables map[string]string, skip string) []Capability {
	definitions := r.Definitions()
	if def, ok := r.Resolve(skip); ok {
		kept := definitions[:0]
		for _, item := range definitions {
			if item.ID != def.ID {
				kept = append(kept, item)
			}
		}
		definitions = kept
	}
	caps := make([]Capability, len(definitions))
	jobs := make(chan int, len(definitions))
	for i := range definitions {
		jobs <- i
	}
	close(jobs)
	var workers sync.WaitGroup
	for range min(4, len(definitions)) {
		workers.Go(func() {
			for i := range jobs {
				def := definitions[i]
				caps[i] = r.discoverTool(ctx, def, executables[def.ID], false)
			}
		})
	}
	workers.Wait()
	return caps
}

// DiscoverTool reruns a selected tool's version and metadata checks. Runner
// owns the external idle/stop fence; never erase cached unknown-tree evidence.
func (r *Registry) DiscoverTool(ctx context.Context, tool, explicit string) Capability {
	def, ok := r.Resolve(tool)
	if !ok {
		return r.Probe(ctx, tool, explicit)
	}
	return r.discoverTool(ctx, def, explicit, true)
}
func (r *Registry) discoverTool(ctx context.Context, def Definition, explicit string, fresh bool) Capability {
	toolCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cap := r.Probe(toolCtx, def.ID, explicit)
	if cap.Available {
		if fresh {
			// Retire only known-stopped cached results for this tool. The Runner must
			// exclude in-flight discovery and verify unknown process stop separately.
			r.modelMu.Lock()
			for key, item := range r.modelCache {
				if strings.HasPrefix(key, def.ID+"\x00") && !item.treeUnknown {
					delete(r.modelCache, key)
				}
			}
			r.modelMu.Unlock()
		}
		var code string
		cap.Models, cap.ModelDiscovery, code, cap.DiscoveryTreeUnknown = r.discoverModelsWithCode(toolCtx, def, cap)
		if cap.ModelDiscovery == "unavailable" {
			if runtime.GOOS == "windows" && def.ID == "dsh" {
				cap.DiscoveryCode = code
				cap.Detail = resolutionIssue(cap.ExecutableSource, code).Detail
				// A version probe alone must never qualify Windows DSH for dispatch.
				cap.Available, cap.Structured = false, false
			} else {
				cap.Detail = "tool detected; model catalog unavailable; discovery incomplete"
			}
		} else if runtime.GOOS == "windows" && def.ID == "dsh" && cap.DiscoveryCode == "startup_environment_stale" {
			cap.Detail = "Desktop CLI found outside Runner process PATH; absolute launcher version and ACP metadata verified"
		}
	}
	if toolCtx.Err() != nil {
		cap.Detail = "tool discovery interrupted; catalog incomplete"
		if runtime.GOOS == "windows" && def.ID == "dsh" {
			cap.Available, cap.Structured = false, false
		}
	}
	return cap
}
