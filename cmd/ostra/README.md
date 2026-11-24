# ostra

Terminal client of the Ostrakon API. Reference: [docs/cli/ostra.md](../../../docs/cli/ostra.md).

## License

`LICENSE` in this directory is the MIT license meant for the future standalone `ostra`
repository. It has **no effect** while `ostra` lives in the AGPL monorepo: the code here
(and the `ostra` binary in the release archives, which ship the root `LICENSE`, see
`scripts/build-bctl.sh`) stays under the root AGPL-3.0 license until the split.

`ostra` only imports `api/internal/cli/...` (enforced by `TestNoAPIInternalImports`), so
the split moves `cmd/ostra` and `internal/cli` with their generated client, nothing else.
