package accountguard

import (
	"path/filepath"
	"testing"
)

func TestPolicyPathForDevelopmentAndReleases(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ACCOUNT_PROTECTION_POLICY", "")
	if _, err := LoadPolicy(filepath.Join(root, "dev", "server")); err != nil {
		t.Fatalf("isolated dev server: %v", err)
	}
	if _, err := LoadPolicy(filepath.Join(root, "releases", "candidate", "server")); err == nil {
		t.Fatal("release server must require policy")
	}
	t.Setenv("ACCOUNT_PROTECTION_POLICY", "relative-policy.json")
	if _, err := LoadPolicy(filepath.Join(root, "dev", "server")); err == nil {
		t.Fatal("relative policy location must be rejected")
	}
	t.Setenv("ACCOUNT_PROTECTION_POLICY", filepath.Join(root, "missing-policy.json"))
	if _, err := LoadPolicy(filepath.Join(root, "dev", "server")); err == nil {
		t.Fatal("missing policy must be rejected")
	}
}
