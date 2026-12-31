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

`.github/workflows/pages.yml` publishes the site when a release is tagged, so it matches the version people download.

**To fix the docs without a release**, commit the fix and run `make docs-fix` on that commit. It tags it `docs-vX.Y.Z-N`, for the last release, and pushes the tag, which publishes. If the app has changed since that release it refuses, because the docs would be ahead of the download. Then put the fix on a branch as well, from the release's newest `docs-` tag, or from `vX.Y.Z` if it has none, and run it there. It also refuses a commit without the last docs fix in it, which would undo that one.

Only these tags can publish, not a branch. The repository has to allow them, once: Settings ▸ Pages ▸ Source is "GitHub Actions", and Settings ▸ Environments ▸ `github-pages` lists the tags `v*` and `docs-v*`.

## Versions

Every run builds the docs of every release, each from its own tag with its own builder, or from its newest `docs-` tag if it has one (`versions.go`). The newest is at the top of the site, and every version is also in a folder, such as `v0.4.0/`. The menu at the top right reads `versions.json`, so old docs list new versions too. Releases from before the site had versions are links to their README.

```sh
cd docs-site && go run . -all -out _site   # the whole site, from the tags here
```

`version.json` says which commit each version was built from, and in which run.
