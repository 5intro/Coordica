package domain

const ExecutionPreflightVersion = 1

// Receipt reports the actual local sandbox probe for this tool and role. A
// successful version discovery is not probe evidence.
type ExecutionPreflightReceipt struct {
	Tool  string `json:"tool"`
	Role  string `json:"role"`
	Code  string `json:"code"`
	Ready bool   `json:"ready"`
}
