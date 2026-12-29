package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A settings file from before annotating existed gets its shortcut.
func TestOldFileGetsTheAnnotateShortcut(t *testing.T) {
	b, err := json.Marshal(Default())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	keys := m["shortcuts"].(map[string]any)
	if _, ok := keys["annotate"]; !ok {
		t.Fatal("no annotate shortcut to take out")
	}
	delete(keys, "annotate")
	b, _ = json.Marshal(m)
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(p)
	if err != nil || c.Shortcuts.Annotate != "Ctrl+Alt+E" {
		t.Errorf("the shortcut is %q, error %v", c.Shortcuts.Annotate, err)
	}
}

// If the user had given that key to something else, theirs keeps working.
func TestAnUpgradeTakesNobodysKey(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"shortcuts":{"toggle":"alt+ctrl+e"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 { // and again from the file it wrote
		c, err := LoadConfig(p)
		if err != nil || c.Shortcuts.Toggle != "alt+ctrl+e" || c.Shortcuts.Annotate != "" {
			t.Errorf("toggle is %q and annotate %q, error %v", c.Shortcuts.Toggle, c.Shortcuts.Annotate, err)
		}
	}
}
