# The docs site

The pages are Markdown in `pages/`. This is a separate Go module, so what it needs never becomes a dependency of Screen Cam.

```sh
make docs                          # from the repo root: builds docs-site/_site
cd docs-site && go test ./...      # builds it too, and checks the links
```

## The editor to try

`{{demo}}` on a page is the annotation editor. It is the app's own code (`internal/edit`), compiled for the browser, so its tools can't fall behind the app.

| Where | What |
|---|---|
| `internal/demo` | the pretend app round the editor: the made-up screen, the feed and the call. Its test holds the call to the app's rules for what it may see, and its messages to the app's words |
| `cmd/webdemo` | hands that to the page |
| `theme/demo.js` | draws it, and passes on the mouse, touch and keys. It takes a key only while the demo has the focus, and only the editor's own |

`{{tools}}` is the table of tools, listed by the editor.

Everything in the pictures is made up, and must stay that way: this site is public. Pages load nothing from anywhere else.

## Going live

`.github/workflows/pages.yml` publishes the site when a release is tagged, so it matches the version people download. Only release tags can publish. To publish a release again, run it by hand from the Actions tab and choose the tag, not a branch. `version.json` on the live site says which commit is up.

The repository's Pages setting has to be "GitHub Actions" first, which is done once.
