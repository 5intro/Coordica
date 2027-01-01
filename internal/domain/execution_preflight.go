package domain

const ExecutionPreflightVersion = 1

// Receipt reports the actual local sandbox probe for this tool and role. A
// successful version discovery is not probe evidence.
type ExecutionPreflightReceipt struct {
	// Optional finite evidence only; prior clients continue reporting the old
	// ready/code pair. A presence comparison never certifies network reachability.
	IsolationRead     bool   `json:"isolation_read,omitempty"`
	IsolationWrite    bool   `json:"isolation_write,omitempty"`
	IsolationReadOnly bool   `json:"isolation_read_only,omitempty"`
	ProxyInheritance  string `json:"proxy_inheritance,omitempty"`
	NetworkState      string `json:"network_state,omitempty"`

	Tool  string `json:"tool"`
	Role  string `json:"role"`
	Code  string `json:"code"`
	Ready bool   `json:"ready"`
}
