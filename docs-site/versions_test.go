package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleasesAreNewestFirstWithTheirLastFix(t *testing.T) {
	var got []string
	for _, r := range releases([]string{"v0.9.0", "docs-v0.9.0-2", "docs-v0.9.0-10", "v0.10.0", "v0.10.0-rc1", "docs-v0.8.0-1", "pre-docs-2026-01-01", "v0.9.1"}) {
		got = append(got, r.Version+"="+r.tag)
	}
	if want := "v0.10.0=v0.10.0 v0.9.1=v0.9.1 v0.9.0=docs-v0.9.0-10"; strings.Join(got, " ") != want {
		t.Errorf("got %v, want %s", got, want)
	}
}

// TestEveryVersionIsBuilt releases this very tree a few times over, in a
// repository of its own, and builds the live site from that.
func TestEveryVersionIsBuilt(t *testing.T) {
	files, err := exec.Command("git", "-C", "..", "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	for _, f := range strings.Split(strings.Trim(string(files), "\x00"), "\x00") {
		if st, err := os.Lstat(filepath.Join("..", f)); err != nil || !st.Mode().IsRegular() {
			continue // gone, or a link to somewhere else
		}
		os.MkdirAll(filepath.Dir(filepath.Join(repo, f)), 0o755)
		if err := copyFile(filepath.Join("..", f), filepath.Join(repo, f)); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(repo)
	run := func(args ...string) {
		t.Helper()
		args = append([]string{"-c", "user.name=t", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)
		if b, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args[10:], err, b)
		}
	}
	add := func(file, text string) {
		t.Helper()
		f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(text)
		f.Close()
		run("add", "-A")
		run("commit", "-q", "-m", file)
	}
	run("init", "-q")
	os.Rename("docs-site", "../docs-site-later-"+filepath.Base(repo))
	add("README.md", "\nold\n")
	run("tag", "v9.7.0") // before there was a docs site
	os.Rename("../docs-site-later-"+filepath.Base(repo), "docs-site")
	add("docs-site/pages/index.md", "\nwith a tpyo\n")
	run("tag", "v9.8.0")
	add("docs-site/pages/index.md", "\nwith it put right\n")
	run("tag", "docs-v9.8.0-1")
	add("internal/edit/bar.go", "\n// new in 9.9\n")
	add("docs-site/pages/index.md", "\nnew in 9.9\n")
	run("tag", "v9.9.0")

	t.Chdir("docs-site")
	out := t.TempDir()
	if err := buildAll(out, "https://example.test/run/1", "docs-v9.8.0-1"); err != nil {
		t.Fatal(err)
	}
	read := func(f string) string { b, _ := os.ReadFile(filepath.Join(out, f)); return string(b) }
	for f, want := range map[string]string{
		"index.html": "new in 9.9", "v9.9.0/index.html": "new in 9.9", "v9.8.0/index.html": "with it put right",
		"version.json": `"v9.9.0"`, "v9.8.0/version.json": `"v9.8.0"`, "v9.8.0/annotate.html": `data-version="v9.8.0"`,
	} {
		if !strings.Contains(read(f), want) {
			t.Errorf("%s doesn't have %q", f, want)
		}
	}
	if strings.Contains(read("v9.8.0/index.html"), "new in 9.9") {
		t.Error("the old docs have what is new")
	}
	var rs []release
	if err := json.Unmarshal([]byte(read("versions.json")), &rs); err != nil || len(rs) != 3 {
		t.Fatalf("versions.json: %v %s", err, read("versions.json"))
	}
	if rs[0].Version != "v9.9.0" || len(rs[0].Pages) != len(pages) || rs[1].URL != "" || !strings.HasSuffix(rs[2].URL, "/tree/v9.7.0#readme") {
		t.Errorf("versions.json: %s", read("versions.json"))
	}
	if b, _ := exec.Command("git", "worktree", "list").Output(); strings.Count(string(b), "\n") != 1 {
		t.Errorf("it left a worktree behind:\n%s", b)
	}

	if err := buildAll(out, "", "docs-v9.6.0-1"); err == nil || !strings.Contains(err.Error(), "doesn't name a release") {
		t.Errorf("a fix for no release: %v", err)
	}
	run("tag", "docs-v9.8.0-2") // on what is now v9.9.0
	if err := buildAll(out, "", "docs-v9.8.0-2"); err == nil || !strings.Contains(err.Error(), "internal/edit/bar.go") {
		t.Errorf("a docs fix that changes the app: %v", err)
	}
}
