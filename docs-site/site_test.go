package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gostega/screen-cam/internal/demo"
)

// The real site, built the way CI and the deploy build it.
func TestTheSiteBuilds(t *testing.T) {
	out := t.TempDir()
	if err := build(out, "https://example.test/run/1", ""); err != nil {
		t.Fatal(err)
	}
	link := regexp.MustCompile(`(?:href|src)="([^"#:]+)"`)
	outside := regexp.MustCompile(`(?:src|<link[^>]*href)="https?:`)
	for _, p := range pages {
		b, err := os.ReadFile(filepath.Join(out, p.file+".html"))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range link.FindAllStringSubmatch(string(b), -1) {
			if _, err := os.Stat(filepath.Join(out, m[1])); err != nil {
				t.Errorf("%s uses %s, which is not in the site", p.file, m[1])
			}
		}
		if m := outside.FindString(string(b)); m != "" {
			t.Errorf("%s loads something from elsewhere: %s", p.file, m)
		}
	}
	files, _ := filepath.Glob("pages/*.md")
	if len(files) != len(pages) {
		t.Errorf("%d files in pages/, %d in the menu", len(files), len(pages))
	}
	if b, _ := os.ReadFile(filepath.Join(out, "editor.wasm")); !bytes.HasPrefix(b, []byte("\x00asm")) {
		t.Error("the editor isn't WebAssembly")
	}
	var st stamp
	b, _ := os.ReadFile(filepath.Join(out, "version.json"))
	if err := json.Unmarshal(b, &st); err != nil || len(st.Commit) != 40 || st.Run == nil {
		t.Errorf("version.json: %s", b)
	}
}

func TestEveryToolIsExplained(t *testing.T) {
	ts := demo.Tools()
	for _, tl := range ts {
		if does[tl.Name] == "" {
			t.Errorf("the table doesn't say what %s does", tl.Name)
		}
		b, _ := os.ReadFile("theme/demo.js")
		if keys := regexp.MustCompile(`const tools = "(\w+)"`).FindSubmatch(b); keys == nil || !strings.Contains(string(keys[1]), strings.ToLower(tl.Letter)) {
			t.Errorf("demo.js doesn't pass on %s", tl.Letter)
		}
	}
	if len(does) != len(ts) {
		t.Errorf("%d tools are explained and there are %d", len(does), len(ts))
	}
}

func TestMistakesInAPageAreNamed(t *testing.T) {
	for md, want := range map[string]string{"# A\n\n{{dmeo}}": "{{dmeo}}", "no title": "title"} {
		if _, err := render(md, 0, stamp{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", md, err, want)
		}
	}
}
