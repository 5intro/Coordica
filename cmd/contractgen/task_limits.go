package main

import (
	"fmt"
	"reflect"

	"coordica/internal/domain"
)

// Both public and native proposal contracts describe the same admission rules.
func applyTaskLimits(t reflect.Type, properties map[string]any) {
	if t == reflect.TypeOf(domain.ReviewInputRetryRequest{}) {
		for _, name := range []string{"expected_version", "expected_candidate_version"} {
			properties[name].(map[string]any)["minimum"] = 1
		}
		for name, maximum := range map[string]int{"expected_candidate_id": 128, "expected_commit": 64, "review_run_id": 128, "reason": 2048} {
			properties[name].(map[string]any)["minLength"] = 1
			properties[name].(map[string]any)["maxLength"] = maximum
			if name != "reason" {
				properties[name].(map[string]any)["pattern"] = domain.ChatIdentifier.String()
			}
		}
		return
	}
	if t == reflect.TypeOf(domain.TaskAcceptanceRequest{}) {
		properties["expected_version"].(map[string]any)["minimum"] = 1
		bounds := map[string]int{
			"acceptance": domain.MaxTaskAcceptanceBytes, "reason": domain.MaxTaskAcceptanceReasonBytes, "expected_candidate_id": 128,
		}
		for field, max := range bounds {
			properties[field].(map[string]any)["minLength"] = 1
			properties[field].(map[string]any)["maxLength"] = max
		}
		properties["expected_candidate_id"].(map[string]any)["pattern"] = domain.ChatIdentifier.String()
		return
	}
	if t == reflect.TypeOf(domain.BudgetRequest{}) {
		for field, maximum := range map[string]int{"max_repairs": domain.MaxOwnerTaskRepairs, "max_retries": domain.MaxOwnerTaskRetries} {
			property := properties[field].(map[string]any)
			property["minimum"], property["maximum"] = 0, maximum
			property["description"] = "Explicit versioned Owner amendment only; must not be below used count. Trial single-run tasks permit only zero. Omission preserves the stored limit."
		}
		properties["budget_seconds"].(map[string]any)["minimum"] = 0
		properties["budget_seconds"].(map[string]any)["maximum"] = domain.MaxTaskBudgetSeconds
		return
	}
	if t != reflect.TypeOf(domain.Task{}) && t != reflect.TypeOf(domain.TaskProposal{}) {
		return
	}
	countRepairs, countRetries := domain.MaxTaskRepairs, domain.MaxTaskRetries
	// Task is a persisted/read record, unlike a TaskProposal. A stored record
	// may contain a later, separately audited Owner budget amendment.
	if t == reflect.TypeOf(domain.Task{}) {
		countRepairs, countRetries = domain.MaxOwnerTaskRepairs, domain.MaxOwnerTaskRetries
		properties["max_repairs"].(map[string]any)["description"] = fmt.Sprintf("Stored limit. POST /tasks initial limit 0–%d; a separate versioned Owner budget amendment after settlement may increase it to %d; trial single-run tasks only zero.", domain.MaxTaskRepairs, countRepairs)
		properties["max_retries"].(map[string]any)["description"] = fmt.Sprintf("Stored limit. POST /tasks initial limit 0–%d; a separate versioned Owner budget amendment after settlement may increase it to %d; trial single-run tasks only zero.", domain.MaxTaskRetries, countRetries)
	}
	for field, maximum := range map[string]int64{
		"budget_seconds": domain.MaxTaskBudgetSeconds, "max_run_seconds": domain.MaxRunDurationSeconds,
		"max_repairs": int64(countRepairs), "max_retries": int64(countRetries),
	} {
		minimum := int64(0)
		properties[field].(map[string]any)["minimum"] = minimum
		properties[field].(map[string]any)["maximum"] = maximum
	}
	properties["max_run_seconds"].(map[string]any)["description"] = "Optional finite operation limit; 0 uses the operation default. Development is progress-managed unless time limits are explicitly enabled."
}
