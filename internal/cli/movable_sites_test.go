package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Microck/vinted-cli/internal/config"
	"github.com/Microck/vinted-cli/internal/vinted"
)

// Changing one site's proxy during the update must not take the logins of
// another site along. Tested inside the package, because VINTED_BASE_URL gives
// a whole test process a single site.
func TestChangingOneSitesProxyLeavesTheOthers(t *testing.T) {
	t.Setenv("VINTED_BASE_URL", "")
	home := t.TempDir()
	a := &App{Profile: "fr", Client: vinted.New(), Paths: config.Paths{CredentialsFile: filepath.Join(home, "credentials.toml")}}
	a.Client.Base = "https://www.vinted.fr"
	a.Cfg.Profiles = map[string]config.ProfileConfig{"fr": {Domain: "www.vinted.fr"}, "es": {Domain: "www.vinted.es"}}
	a.Creds.Profiles = map[string]config.Session{"fr": {GalletonID: "vinted-a"}, "es": {GalletonID: "vinted-b"}}
	old := a.privateEngineDir()
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"adapters.json": `{"providers":[{"name":"vinted-fr"}]}`}
	for _, s := range a.Creds.Profiles {
		files[fmt.Sprintf("s-%x.session-v2", s.GalletonID)] = ""
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(old, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	current := []string{a.Client.Base}
	a.proxyURL = "http://proxy.invalid:3128"
	if _, err := a.movableSites(current, false); err == nil {
		t.Fatal("moved a direct login to a proxy")
	}
	if got, err := a.movableSites(current, true); err != nil || !slices.Equal(got, current) {
		t.Fatalf("sites %v, %v", got, err)
	}
	a.proxyURL = ""
	if got, err := a.movableSites(current, false); err != nil || len(got) != 2 {
		t.Fatalf("sites with an unchanged route: %v, %v", got, err)
	}
}
