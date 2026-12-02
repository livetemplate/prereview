//go:build browser

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestE2E_Welcome (W1 D16): the first open of a team of 1, with no settings
// file, shows the welcome card. Save writes the login and identities to the
// settings file beside the prefs, and after a reload the card is gone.
func TestE2E_Welcome(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 1200, 800)
	diag := captureDiag(t, p)
	settings := filepath.Join(filepath.Dir(p.repo), "settings.yml")
	if err := os.Remove(settings); err != nil { // the harness skips the card for every other test
		t.Fatal(err)
	}
	p.waitReady()

	if err := chromedp.Run(p.ctx,
		chromedp.WaitVisible(`.welcome-card input[name=login]`, chromedp.ByQuery),
		chromedp.SendKeys(`.welcome-card input[name=login]`, "ravi", chromedp.ByQuery),
		chromedp.SendKeys(`.welcome-card textarea[name=identities]`, "ravi@acme.dev\nravi@gmail.com", chromedp.ByQuery),
		chromedp.Click(`.welcome-card button[name=saveWelcome]`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`.welcome-card`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("welcome card: %v%s", err, diag())
	}

	deadline := time.Now().Add(5 * time.Second)
	var data []byte
	for {
		data, _ = os.ReadFile(settings)
		if strings.Contains(string(data), "ravi@gmail.com") || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got := string(data); !strings.Contains(got, "login: ravi") || !strings.Contains(got, "- ravi@acme.dev") || !strings.Contains(got, "- ravi@gmail.com") {
		t.Fatalf("settings.yml = %q, want the login and both identities%s", got, diag())
	}

	var shown bool
	if err := chromedp.Run(p.ctx,
		chromedp.Reload(),
		chromedp.WaitVisible(`#files-drawer button.file-btn`, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector('.welcome-card')`, &shown),
	); err != nil {
		t.Fatalf("reload: %v%s", err, diag())
	}
	if shown {
		t.Fatalf("the welcome card came back after Save%s", diag())
	}
}
