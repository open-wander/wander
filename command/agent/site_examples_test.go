package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/open-wander/wander/site/examples"
)

func TestSiteMultiNodeConfigsParse(t *testing.T) {
	configs := map[string]string{
		"server.hcl":   examples.MultiNodeServerConfig,
		"client-1.hcl": examples.MultiNodeClientOneConfig,
		"client-2.hcl": examples.MultiNodeClientTwoConfig,
	}

	for name, content := range configs {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := ParseConfigFile(path); err != nil {
				t.Fatalf("parse published configuration: %v", err)
			}
		})
	}
}

func TestSiteOpenBaoConfigParses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "openbao.hcl")
	if err := os.WriteFile(path, []byte(examples.OpenBaoAgentConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := ParseConfigFile(path)
	if err != nil {
		t.Fatalf("parse published configuration: %v", err)
	}
	vault := config.Vault
	if vault.Token != "" {
		t.Fatal("the tutorial must not set a token, or the token workflow turns on")
	}
	if vault.DefaultIdentity == nil || !slices.Equal(vault.DefaultIdentity.Audience, []string{"openbao.io"}) {
		t.Fatalf("default_identity audience = %#v, want [openbao.io]", vault.DefaultIdentity)
	}
}
