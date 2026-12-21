# Releasing Clawgo

Prepare a pull request that updates `clientVersion` in `cmd/clawgo/main.go` and moves the changes under `## Unreleased` into a dated `## X.Y.Z - YYYY-MM-DD` section in `CHANGELOG.md`. Leave the empty Unreleased heading in place.

After merging, wait for CI on that exact main commit. Run **Release** on main with the version and `dry_run` enabled. The workflow tests the Go module, builds the Linux amd64 and arm64 binaries, checks the amd64 client against a local pairing bridge and verifies the archives. Manual runs cannot publish.

After a successful rehearsal, sign an annotated `vX.Y.Z` tag at the same commit with the fleet release key. Verify the signature and target before pushing just that tag. The tag push publishes the dated changelog section, source archives, Linux bundle, inventory and checksums through OpenClaw’s shared release workflow. It also checks the Go proxy and runs the downloaded amd64 binary against a local bridge.

Confirm the public notes and every asset digest, then check `GOPROXY=https://proxy.golang.org go list -m github.com/clawdbot/clawgo@vX.Y.Z`. Keep the existing module path. Never move a published tag.
