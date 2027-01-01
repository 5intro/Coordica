package networkconfig

import (
	"reflect"
	"testing"
)

func TestComponentProxyIsolation(t *testing.T) {
	source := []string{
		"Path=fixture", "https_proxy=http://ambient.invalid:80",
		"NO_PROXY=localhost", "COORDICA_UPDATE_HTTPS_PROXY=http://update.invalid:81",
		"COORDICA_GIT_HTTPS_PROXY=http://git.invalid:82",
		"COORDICA_MODEL_HTTPS_PROXY=http://model.invalid:83",
		"COORDICA_SANDBOX_PROXY_MODE=direct", "COORDICA_GIT_PROXY_MODE=custom",
	}
	for _, tc := range []struct {
		c    Component
		want map[string]string
	}{
		{Update, map[string]string{"HTTPS_PROXY": "http://update.invalid:81", "NO_PROXY": "localhost"}},
		{Git, map[string]string{"HTTPS_PROXY": "http://git.invalid:82"}},
		{Model, map[string]string{"HTTPS_PROXY": "http://model.invalid:83", "NO_PROXY": "localhost"}},
		{Sandbox, map[string]string{}},
	} {
		t.Run(string(tc.c), func(t *testing.T) {
			got, err := Resolve(source, tc.c, "")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("proxy isolation failed for %s: %v", tc.c, got)
			}
			child := ChildEnvironment(source, got)
			for _, e := range child {
				if isPrivateProxy(e) {
					t.Fatal("private component settings leaked")
				}
			}
		})
	}
}

func TestLegacySharedProxyPreservesLegacyConfigWithExplicitOverride(t *testing.T) {
	legacy := "http://legacy.invalid:1234"
	source := []string{"HTTPS_PROXY=" + legacy, "NO_PROXY=localhost"}
	for _, c := range []Component{Git, Model, Sandbox} {
		got, err := Resolve(source, c, legacy)
		if err != nil || got["HTTPS_PROXY"] != legacy {
			t.Fatalf("%s lost legacy shared proxy", c)
		}
	}
	direct, err := Resolve(append(source, "COORDICA_MODEL_PROXY_MODE=direct"), Model, legacy)
	if err != nil || len(direct) != 0 {
		t.Fatal("dedicated profile did not override legacy")
	}
	got, err := Resolve(source, Update, legacy)
	if err != nil || got["HTTPS_PROXY"] != legacy {
		t.Fatal("updater lost migration", err)
	}
}

func TestExplicitDirectAndInvalidSettings(t *testing.T) {
	for _, bad := range [][]string{
		{"COORDICA_GIT_PROXY_MODE=unknown"},
		{"COORDICA_GIT_HTTPS_PROXY=ftp://fixture.invalid"},
		{"COORDICA_GIT_HTTPS_PROXY=http://fixture.invalid/path"},
	} {
		if _, err := Resolve(bad, Git, ""); err == nil {
			t.Fatal("invalid proxy accepted")
		}
	}
	got, err := Resolve([]string{"HTTPS_PROXY=http://ambient.invalid", "COORDICA_GIT_PROXY_MODE=direct"}, Git, "")
	if err != nil || len(got) != 0 {
		t.Fatal("direct mode inherited proxy", err)
	}
}
