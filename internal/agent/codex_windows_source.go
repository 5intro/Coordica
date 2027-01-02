package agent

import (
	"context"
	"sync"
	"time"
)

// Local source discovery is deliberately separate from model/task settings.
type codexAppxPackage struct {
	Name              string
	PackageFullName   string
	PackageFamilyName string
	InstallLocation   string
	Version           string
	Architecture      string
	SignatureKind     string
	Status            string
	IsDevelopmentMode bool
	IsFramework       bool
	IsResourcePackage bool
}
type codexPackageObservation struct {
	packages    []codexAppxPackage
	code        string
	treeUnknown bool
}
type codexPackageCache struct {
	mu    sync.Mutex
	until time.Time
	value codexPackageObservation
}

// No stale success after a failed query; a lost process-tree receipt is never
// cleared by selecting another installation.
func (r *Registry) codexPackages(ctx context.Context, fresh bool) codexPackageObservation {
	c := &r.codexPackageCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.value.treeUnknown || (!fresh && time.Now().Before(c.until)) {
		return c.value
	}
	if ctx.Err() != nil {
		return codexPackageObservation{code: "package_query_failed"}
	}
	query := r.codexAppxQuery
	if query == nil {
		query = queryWindowsCodexPackages
	}
	value := query(ctx)
	c.value = value
	c.until = time.Now().Add(5 * time.Second)
	return value
}
