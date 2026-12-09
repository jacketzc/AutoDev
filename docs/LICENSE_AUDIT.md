# License audit and candidate recommendation

## Repository reviewed

The tracked tree and available local history at `9008ad5a7936e698b8816568592b21096fad6558` contain no project license file, SPDX declaration, or separate third-party notice. The tree has Go sources, shell invocation examples, configuration, Markdown, and Python fixtures. The available Git history records commit authorship. Confirm the rights holder and provenance of any copied or adapted code, generated material, documentation, and assets before granting distribution rights. The separate demo and release-prep changes were outside this audit. [GitHub licensing guidance](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/licensing-a-repository)

## Dependencies and binary notices

The pinned modules below are recorded in `go.mod` and `go.sum`. Both appear in the local Linux amd64 binary's `go version -m` output. The audit inspected the license text in each pinned module using the local Go module cache. [Module manifest](../go.mod) · [Module checksums](../go.sum)

| Component | License evidence | Binary distribution follow-up |
| --- | --- | --- |
| `github.com/BurntSushi/toml v1.4.0` | MIT, upstream `COPYING` | Include the original copyright and permission notice. |
| `golang.org/x/sys v0.30.0` | BSD-3-Clause, upstream `LICENSE`, with upstream `PATENTS` | Include the upstream copyright, license terms and disclaimer in the distribution materials. Preserve the upstream patent notice alongside them. |
| Go 1.27.5 runtime and standard library | Go toolchain `LICENSE` and `PATENTS` | Include applicable toolchain notices for the actual release build. Review the final linked packages for any additional component-specific notices. |
| Git and Codex CLI | Invoked as external executables | Confirm their executables and assets are absent from the final package when checking its contents. |

## Candidate for maintainer approval

Consider **Apache-2.0** for the project if the rights holders want permissive reuse with an express contributor patent grant. Confirm who can grant the required rights, document the decision, and preserve the applicable third-party notices in the source or binary distribution materials as their terms require. Apache-2.0 is a recommendation pending that decision. This audit records no adoption of a project license. [Apache License 2.0](https://opensource.org/license/apache-2.0)

The local candidate and test evidence can support maintainer review. Before any public source or binary distribution, confirm authorization for that distribution and inspect the exact package for notices, bundled components, demo provenance, and sensitive material.
