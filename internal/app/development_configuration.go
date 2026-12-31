package app

import (
	"coordica/internal/domain"
	"coordica/internal/store"
)

// Defaults select work, not a global product allowlist. A task still names its
// authorized tool; each Run pins the receiving node's explicit model settings.
func validateDevelopmentChoice(_ *store.Tx, settings domain.AutomationSettings) error {
	// Desired settings are allowed before pairing or discovery. They do not
	// certify a capability, and taskExecution still requires an exact report
	// before a claim. A missing model must never cause a silent substitution.
	if err := domain.ValidateToolID(settings.DevelopmentTool); err != nil {
		return err
	}
	return domain.ValidateModelOptions([]domain.ModelOption{{ID: settings.DevelopmentModel}})
}

func taskExecution(node domain.Node, tool string, settings domain.AutomationSettings) (string, string, bool) {
	for _, preference := range node.Tools {
		if preference.Tool == tool && (preference.Model != "" || preference.ReasoningEffort != "") {
			return nodeExecution(node, tool) // Invalid explicit choices never fall back.
		}
	}
	legacy := domain.DefaultAutomationSettings()
	if tool != settings.DevelopmentTool || tool == legacy.DevelopmentTool && settings.DevelopmentModel == legacy.DevelopmentModel {
		return nodeExecution(node, tool)
	}
	for _, cap := range node.Capabilities {
		if cap.Tool == tool {
			return settings.DevelopmentModel, "", domain.ValidateExecutionOptions(cap, settings.DevelopmentModel, "") == nil
		}
	}
	return "", "", false
}
