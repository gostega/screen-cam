// Command docs-site builds Screen Cam's documentation: Markdown pages, and the
// annotation editor compiled to run in them. See README.md.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"html/template"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	goldhtml "github.com/yuin/goldmark/renderer/html"

	"github.com/gostega/screen-cam/internal/demo"
)

// pages is the site in reading order: the file under pages/, and its short
// name in the menu.
var pages = []struct{ file, label string }{
	{"index", "Screen Cam"},
	{"annotate", "Annotate"},
}

// stamp says which Screen Cam the site was built from. It is shown on every
// page, and served as version.json so a deploy can be checked.
type stamp struct {
	Version string  `json:"version"`
	Commit  string  `json:"commit"`
	Built   string  `json:"built"`
	Run     *string `json:"run"`
}

func main() {
	out := flag.String("out", "_site", "folder to write the site to")
	run := flag.String("run", "", "address of the CI run building this")
	version := flag.String("version", "", "the release this is, instead of asking git")
	all := flag.Bool("all", false, "build every release's docs, from their tags, for the live site")
	tag := flag.String("tag", "", "with -all, the tag being published")
	flag.Parse()
	err := error(nil)
	if *all {
		err = buildAll(*out, *run, *tag)
	} else {
		err = build(*out, *run, *version)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "docs-site:", err)
		os.Exit(1)
	}
}

func build(out, run, version string) error {
	if version == "" {
		v, err := git("describe", "--tags", "--match", "v*", "--always")
		if err != nil {
			return err
		}
		version = v
	}
	commit, err := git("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	st := stamp{Version: version, Commit: commit, Built: time.Now().UTC().Format(time.RFC3339)}
	if run != "" {
		st.Run = &run
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for i, p := range pages {
		md, err := os.ReadFile(filepath.Join("pages", p.file+".md"))
		if err != nil {
			return err
		}
		page, err := render(string(md), i, st)
		if err != nil {
			return fmt.Errorf("pages/%s.md: %w", p.file, err)
		}
		if err := os.WriteFile(filepath.Join(out, p.file+".html"), page, 0o644); err != nil {
			return err
		}
	}
	for _, f := range []string{"site.css", "site.js", "demo.js"} {
		if err := copyFile(filepath.Join("theme", f), filepath.Join(out, f)); err != nil {
			return err
		}
	}
	if err := editor(out); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := os.WriteFile(filepath.Join(out, "version.json"), append(b, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("built %d pages from Screen Cam %s in %s\n", len(pages), st.Version, out)
	return nil
}

// editor puts the editor in out, with the Go toolchain's own script to start it
// and a picture to show until it has loaded.
func editor(out string) error {
	to, err := filepath.Abs(filepath.Join(out, "editor.wasm"))
	if err != nil {
		return err
	}
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", to, "./cmd/webdemo")
	cmd.Dir, cmd.Env = "..", append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build the editor: %w\n%s", err, b)
	}
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return err
	}
	if err := copyFile(filepath.Join(strings.TrimSpace(string(root)), "lib", "wasm", "wasm_exec.js"), filepath.Join(out, "wasm_exec.js")); err != nil {
		return err
	}
	var b bytes.Buffer
	if err := png.Encode(&b, demo.Marked()); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "marked.png"), b.Bytes(), 0o644)
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o644)
}

func git(args ...string) (string, error) {
	b, err := exec.Command("git", args...).Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(b)), nil
}

var (
	// markdown lets a page have HTML in it. The pages are this repository's own.
	markdown = goldmark.New(goldmark.WithExtensions(extension.Table), goldmark.WithRendererOptions(goldhtml.WithUnsafe()))
	heading  = regexp.MustCompile(`<h1>(.*?)</h1>`)
	unknown  = regexp.MustCompile(`\{\{.*?\}\}`)
)

// render makes page i. {{demo}} is the editor, and {{tools}} the table of its
// tools, which comes from the editor itself.
func render(md string, i int, st stamp) ([]byte, error) {
	hasDemo := strings.Contains(md, "{{demo}}")
	if hasDemo {
		b, err := os.ReadFile(filepath.Join("theme", "demo.html"))
		if err != nil {
			return nil, err
		}
		md = strings.Replace(md, "{{demo}}", strings.TrimSpace(string(b)), 1)
	}
	md = strings.Replace(md, "{{tools}}", tools(), 1)
	if m := unknown.FindString(md); m != "" {
		return nil, fmt.Errorf("%s isn't something the builder knows", m)
	}
	var body bytes.Buffer
	if err := markdown.Convert([]byte(md), &body); err != nil {
		return nil, err
	}
	m := heading.FindStringSubmatch(body.String())
	if m == nil {
		return nil, errors.New("it has no # title")
	}
	title := html.UnescapeString(m[1]) + " · Screen Cam docs"
	if i == 0 {
		title = "Screen Cam docs"
	}
	type link struct {
		Href, Label string
		Current     bool
	}
	var nav []link
	for j, p := range pages {
		nav = append(nav, link{p.file + ".html", p.label, i == j})
	}
	data := map[string]any{"Title": title, "Nav": nav, "Body": template.HTML(body.String()), "Stamp": st, "Demo": hasDemo}
	if i+1 < len(pages) {
		data["Next"] = nav[i+1]
	}
	t, err := template.ParseFiles(filepath.Join("theme", "page.html"))
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	err = t.Execute(&b, data)
	return b.Bytes(), err
}

// does is what each tool is for.
var does = map[string]string{
	"Select":    "pick a mark, drag to move it, `Delete` to remove it",
	"Arrow":     "point at something; `Shift` keeps it straight",
	"Line":      "underline something; it is always level",
	"Box":       "put a box round something; `Shift` makes it square",
	"Circle":    "put a circle round something; `Shift` makes it round",
	"Text":      "click, type, then press `Enter`",
	"Number":    "each click puts down the next number",
	"Pixelate":  "blur an area into blocks",
	"Black box": "hide an area completely",
	"Highlight": "mark an area as a highlighter pen would",
}

func tools() string {
	var b strings.Builder
	b.WriteString("| Key | Tool | What it does |\n|---|---|---|\n")
	for _, t := range demo.Tools() {
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", t.Letter, t.Name, does[t.Name])
	}
	return b.String()
}
