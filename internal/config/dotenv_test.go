package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	env := "# c\nexport NEEV_TLS_FINGERPRINT='AB:CD'\nNEEV_CHAT_MODEL=from-file\nNEEV_ORG_ID=org1 # note\nOTHER_VAR=x\n"
	os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600)
	t.Setenv("NEEV_TLS_FINGERPRINT", "")
	t.Setenv("NEEV_ORG_ID", "")
	t.Setenv("OTHER_VAR", "")
	t.Setenv("NEEV_CHAT_MODEL", "from-env")

	if got, _ := LoadDotEnv(dir); len(got) != 0 {
		t.Fatal("loaded .env outside the ProjectDoc folder")
	}
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module projectdoc\n\ngo 1.22\n"), 0o600)
	if _, err := LoadDotEnv(dir); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"NEEV_TLS_FINGERPRINT": "AB:CD", "NEEV_CHAT_MODEL": "from-env", "NEEV_ORG_ID": "org1", "OTHER_VAR": ""} {
		if got := os.Getenv(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}
