// Package configtest bevat testhelpers voor de centrale configuratie.
package configtest

import (
	"testing"

	"github.com/developer-overheid-nl/don-crawler/internal/config"
)

// SetDataDir activeert de standaardconfiguratie met dir als DATADIR en
// herstelt de vorige configuratie na de test.
func SetDataDir(t *testing.T, dir string) {
	t.Helper()

	cfg := config.Defaults()
	cfg.DataDir = dir
	t.Cleanup(config.Set(cfg))
}
