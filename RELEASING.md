# Releasing

One version number for everything: the Composer package, `proxy/`, `go/`, `go/laravelgo`, `crates/laneshift` and
`crates/laneshift-laravel`. The commands below are for 0.9.0; change the numbers for the next one.

Order matters: `go/` and the `laneshift` crate go out first, then the adapters that require them. A published crate
version or Go tag cannot be replaced, only superseded, so never move a tag that has been pushed.

You need push rights, `gh` logged in, a `cargo login` token, Rust 1.99 or newer (`rustc -V`; the adapter needs it) and
Go 1.27. Run every block from the repository root.

## 0. The release commit

On a branch, then merged to `main` through a pull request:

- `CHANGELOG.md`: `## Unreleased` becomes `## 0.9.0 - YYYY-MM-DD` (keep an empty `## Unreleased` above it).
- Versions: `crates/laneshift/Cargo.toml`, `crates/laneshift-laravel/Cargo.toml` (its `laneshift` dependency too), both
  `Cargo.lock` files, the install snippets in `crates/*/README.md`, and the `go` requirement in `go/laravelgo/go.mod`.
- `README.md`, "Status and limitations": latest release is `v0.9.0`.
- `docs/upgrade.md`: a section for the new version.
- Docs: drop any "not in a release yet" wording for what ships.
- Run the generated-code builds for all four lane kinds (`LANESHIFT_SLOW=1 vendor/bin/pest
  tests/AddCommandTest.php`) on the previous version's tree: the 0.8.0 release shipped Rust `install` lanes that did
  not compile because only `make:lane` lanes were built. The generated lanes require the version being released, so
  these tests fail until its Go tag and crate are published (steps 1 and 2); run them again after step 3.

Then, on the merged commit, with CI green:

```bash
git checkout main && git pull --ff-only
git status --short                                   # must print nothing
(cd crates/laneshift && cargo publish --dry-run --locked)
```

## 1. Go module

```bash
git tag go/v0.9.0
git push origin go/v0.9.0
GOPROXY=https://proxy.golang.org go list -m github.com/dply-io/laneshift/go@v0.9.0
```

## 2. Rust crate

```bash
(cd crates/laneshift && cargo publish --locked)
```

## 3. Composer package and proxy

After the crate, because the new config export needs lanes built on the new libraries. Packagist picks up `v0.9.0` by
itself; there is nothing to publish.

```bash
git tag v0.9.0 go/v0.9.0          # the same commit as go/v0.9.0, even if main has moved
git tag proxy/v0.9.0 go/v0.9.0
git push origin v0.9.0 proxy/v0.9.0
```

## 4. Laravel Rust adapter

A `cargo` or `rustc` from another install (Homebrew, for one) can shadow rustup's even under `rustup run`, so put the
toolchain first on `PATH`:

```bash
export PATH="$(dirname "$(rustup which --toolchain stable rustc)"):$PATH"
rustc -V                                              # must be 1.99 or newer
(cd crates/laneshift-laravel && cargo publish --dry-run --locked && cargo publish --locked)
```

`laneshift = { version = "0.9", path = "../laneshift" }` stays as it is: cargo drops `path` when publishing.

## 5. Laravel Go adapter

`go/laravelgo/go.mod` already requires `go` v0.9.0 and has a `replace => ../` so the tree builds before that tag
exists. Remove the `replace`, which also writes the `go.sum` lines:

```bash
git checkout -b release-laravelgo-0.9.0
(cd go/laravelgo && go mod edit -dropreplace=github.com/dply-io/laneshift/go && GOPROXY=https://proxy.golang.org go mod tidy && go build ./... && go vet ./... && go test ./...)
git commit -am "go/laravelgo: require go v0.9.0 without the replace"
git push -u origin release-laravelgo-0.9.0
gh pr create --fill
```

Merge it, then tag the merged commit:

```bash
git checkout main && git pull --ff-only
grep -c '^replace' go/laravelgo/go.mod                # must print 0
git tag go/laravelgo/v0.9.0
git push origin go/laravelgo/v0.9.0
GOPROXY=https://proxy.golang.org go list -m github.com/dply-io/laneshift/go/laravelgo@v0.9.0
```

## 6. GitHub release

The notes are the changelog section, without its heading.

```bash
NOTES=$(mktemp)
awk '/^## /{p=/^## 0\.9\.0 /; next} p' CHANGELOG.md > "$NOTES"
gh release create v0.9.0 --verify-tag --title v0.9.0 --notes-file "$NOTES"
```

## 7. Put the replace back

So CI tests `go/laravelgo` against the `go/` in the tree, not the published one. Through a pull request:

```bash
git checkout -b restore-laravelgo-replace
(cd go/laravelgo && go mod edit -replace=github.com/dply-io/laneshift/go=../ && go mod tidy && go build ./...)
git commit -am "go/laravelgo: build against the tree again"
git push -u origin restore-laravelgo-replace
gh pr create --fill
```

## What cannot be checked in advance

| Check | Possible after |
|---|---|
| `cargo package` / `publish --dry-run` of `laneshift-laravel` (it resolves `laneshift` from crates.io) | step 2 |
| `go/laravelgo` building, and its `go.sum`, without the `replace` | step 1 |
| `go get` of `go/laravelgo@v0.9.0` | step 5 |
| Packagist listing `v0.9.0` | step 3 |

Until its release, `laneshift-laravel` is checked from the tree (`cargo test`, path dependency) and `go/laravelgo`
through its `replace`.
