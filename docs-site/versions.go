package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The live site has the docs of every release, each built from that release's
// own tag. A docs-vX.Y.Z-N tag stands in for vX.Y.Z: the same release with its
// docs put right. See README.md.

var (
	releaseTag = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)
	fixTag     = regexp.MustCompile(`^docs-(v\d+\.\d+\.\d+)-(\d+)$`)
)

// release is one version in the menu, which reads them from versions.json. It
// is in a folder of its own, or if it is from before this site, at URL.
type release struct {
	Version string   `json:"version"`
	Pages   []string `json:"pages,omitempty"`
	URL     string   `json:"url,omitempty"`
	tag     string   // what to build it from
}

// releases picks the releases out of a repository's tags, newest first, each
// with the tag to build it from.
func releases(tags []string) []release {
	fixes := map[string]int{}
	for _, t := range tags {
		if m := fixTag.FindStringSubmatch(t); m != nil {
			n, _ := strconv.Atoi(m[2])
			fixes[m[1]] = max(fixes[m[1]], n)
		}
	}
	var rs []release
	for _, t := range tags {
		if !releaseTag.MatchString(t) {
			continue
		}
		r := release{Version: t, tag: t}
		if n := fixes[t]; n > 0 {
			r.tag = fmt.Sprintf("docs-%s-%d", t, n)
		}
		rs = append(rs, r)
	}
	slices.SortFunc(rs, func(a, b release) int { return slices.Compare(numbers(b.Version), numbers(a.Version)) })
	return rs
}

func numbers(version string) []int {
	var ns []int
	for _, s := range releaseTag.FindStringSubmatch(version)[1:] {
		n, _ := strconv.Atoi(s)
		ns = append(ns, n)
	}
	return ns
}

// buildAll writes every release's docs to out/vX.Y.Z, and the newest to out
// itself. tag is the one being published, or "".
func buildAll(out, run, tag string) error {
	out, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	list, err := git("tag", "--list")
	if err != nil {
		return err
	}
	rs := releases(strings.Fields(list))
	if m := fixTag.FindStringSubmatch(tag); strings.HasPrefix(tag, "docs-") &&
		(m == nil || !slices.ContainsFunc(rs, func(r release) bool { return r.Version == m[1] })) {
		return fmt.Errorf("%s doesn't name a release: it should be like docs-v1.2.3-1", tag)
	}
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	newest := ""
	for i := range rs {
		r := &rs[i]
		if _, err := git("cat-file", "-e", r.tag+":docs-site/versions.go"); err != nil {
			r.URL = "https://github.com/gostega/screen-cam/tree/" + r.Version + "#readme"
			continue
		}
		if err := onlyDocs(*r); err != nil {
			return err
		}
		if err := buildTag(*r, filepath.Join(out, r.Version), run); err != nil {
			return fmt.Errorf("%s: %w", r.tag, err)
		}
		found, _ := filepath.Glob(filepath.Join(out, r.Version, "*.html"))
		for _, f := range found {
			r.Pages = append(r.Pages, filepath.Base(f))
		}
		if newest == "" {
			newest = r.Version
		}
	}
	if newest == "" {
		return errors.New("no release has docs to build")
	}
	// Only the ones with something to read.
	rs = slices.DeleteFunc(rs, func(r release) bool {
		_, err := git("cat-file", "-e", r.tag+":README.md")
		return r.URL != "" && err != nil
	})
	if err := os.CopyFS(out, os.DirFS(filepath.Join(out, newest))); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(rs, "", "  ")
	return os.WriteFile(filepath.Join(out, "versions.json"), append(b, '\n'), 0o644)
}

// onlyDocs refuses a docs fix that has more than docs in it: the pages would
// be about an app that nobody can download yet.
func onlyDocs(r release) error {
	if r.tag == r.Version {
		return nil
	}
	changed, err := git("diff", "--name-only", r.Version, r.tag, "--", ":(top)*.go", ":(top)go.mod", ":(top)go.sum",
		":(top,exclude)docs-site", ":(top,exclude)cmd/webdemo", ":(top,exclude)internal/demo", ":(top,exclude)*_test.go")
	if err != nil {
		return err
	}
	if changed != "" {
		return fmt.Errorf("%s changes the app as well as the docs of %s:\n%s\nPut the docs fix on a branch from the docs- tag before it, or from %s if there is none, and tag that", r.tag, r.Version, changed, r.Version)
	}
	return nil
}

// buildTag builds one release's docs with that release's own builder.
func buildTag(r release, out, run string) error {
	dir, err := os.MkdirTemp("", "docs-site-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	tree := filepath.Join(dir, r.Version)
	if _, err := git("worktree", "add", "--detach", tree, r.tag); err != nil {
		return err
	}
	defer git("worktree", "remove", "--force", tree)
	cmd := exec.Command("go", "run", ".", "-out", out, "-run", run, "-version", r.Version)
	cmd.Dir, cmd.Stdout, cmd.Stderr = filepath.Join(tree, "docs-site"), os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(out, "index.html")); errors.Is(err, fs.ErrNotExist) {
		return errors.New("it built no index.html")
	}
	return nil
}
