# License audit and candidate recommendation

## Repository reviewed

The tracked tree and available local history at `9008ad5a7936e698b8816568592b21096fad6558` contain no project license file, SPDX declaration, or separate third-party notice. The tree has Go sources, shell invocation examples, configuration, Markdown, and Python fixtures. The available Git history records commit authorship. Confirm the rights holder and provenance of any copied or adapted code, generated material, documentation, and assets before granting distribution rights. The separate demo and release-prep changes were outside this audit. [GitHub licensing guidance](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/licensing-a-repository)

## Dependencies and binary notices

The pinned modules below are recorded in `go.mod` and `go.sum`. Both appear in the local Linux amd64 binary's `go version -m` output. The audit inspected the license text in each pinned module using the local Go module cache. [Module manifest](../go.mod) · [Module checksums](../go.sum)

| Component | License evidence | Binary distribution follow-up |
| --- | --- | --- |
| `github.com/BurntSushi/toml v1.4.0` | MIT, upstream `COPYING` | Include the original copyright and permission notice. |
| `golang.org/x/sys v0.30.0` | BSD-3-Clause, upstream `LICENSE`, with upstream `PATENTS` | Include the upstream copyright, license terms and disclaimer in the distribution materials. Preserve the upstream patent notice alongside them. |
| Go runtime and standard library | Go toolchain `LICENSE` and `PATENTS` | Include applicable notices from the toolchain used for the distributed binary. Review the final linked packages for any additional component-specific notices. |
| Git and Codex CLI | Invoked as external executables | Confirm their executables and assets are absent from the final package when checking its contents. |

## Candidate for maintainer approval

**Proposal pending approval: MIT.** The MIT license would allow permissive reuse and require retaining the copyright and permission notices. Adoption requires explicit approval from the rights holders and confirmation of the copyright notice. The repository's licensing status remains undecided. Applicable third-party notices must accompany distributions as their terms require. [MIT license text](https://opensource.org/license/mit)

The local candidate and test evidence can support maintainer review. Before any public source or binary distribution, confirm authorization for that distribution and inspect the exact package for notices, bundled components, demo provenance, and sensitive material.
