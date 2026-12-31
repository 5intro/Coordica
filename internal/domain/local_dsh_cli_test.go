package domain

import "testing"

func TestDSHDiscoveryReportOnlySafeMetadata(t *testing.T) {
	base := Capability{Tool: "dsh", ExecutableSource: "explicit", DiscoveryCode: "ready", Version: "1.2.3", Available: true, Structured: true, Detail: "ready"}
	if err := ValidateCapabilities([]Capability{base}); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Capability){
		func(c *Capability) { c.ExecutableSource = `C:\Private\dsh.cmd` },
		func(c *Capability) { c.DiscoveryCode = "PRIVATE_ENV" },
		func(c *Capability) { c.Detail = `C:\Private\dsh.cmd` },
		func(c *Capability) { c.Version = "1.2.3 PRIVATE_TOKEN" },
		func(c *Capability) { c.DiscoveryCode = "acp_handshake_failed"; c.Detail = c.DiscoveryCode },
		func(c *Capability) { c.Tool = "codex" },
	} {
		c := base
		mutate(&c)
		if ValidateCapabilities([]Capability{c}) == nil {
			t.Fatalf("unsafe DSH report accepted: %+v", c)
		}
	}
}
