# Ubuntu `.deb` packaging

This builder packages the executable built from `cmd/ardents-next` and static enrollment files for
Ubuntu `amd64`. The `make package-e2e` profile checks the installed package
contents and verifies that a user-owned state marker survives upgrade, removal,
and purge.

`make package-ubuntu-deb` runs `build.sh` with these environment variables:

- `ARDENTS_PACKAGE_PROGRAM`: the exact Linux `amd64` executable built from `cmd/ardents-next`;
- `ARDENTS_PACKAGE_STATIC_ROOT`: the independently pinned static enrollment
  directory containing `SHA256SUMS`, `RELEASE`, the Release root, and metadata.
  Supply the executable separately through `ARDENTS_PACKAGE_PROGRAM`.
- `ARDENTS_PACKAGE_VERSION`: the Debian package version, also used in the
  installed enrollment path; and
- `ARDENTS_PACKAGE_OUTPUT`: an absolute path outside the repository for the
  generated `.deb`. Its immediate parent must exist, be owned by the builder,
  and disallow group and other writes. The builder stages the package in that
  directory and publishes it at an unused final name.

The builder uses the repository Go toolchain and the reviewed Enrollment
implementation to check the exact staged v6 inventory and executable digest
before producing the package.

The package contains only:

```text
/usr/lib/ardents/ardents
/usr/share/ardents/enrollment/<package-version>/<static enrollment entries>
/usr/bin/ardents
```

The package manager records those payload files as root-owned. The executable
and launcher have mode `0755`. Static enrollment files have mode `0644`.
Package-owned files and directories disallow group and world writes.

The launcher executes `/usr/lib/ardents/ardents` directly. User data, Authority
and Release state, and service units live outside the package's payload.

Verify a distributed `.deb` against its independently delivered digest before
running `dpkg -i`. Endpoint startup follows the
[platform delivery procedure](../../docs/reference/commands.md#protected-endpoint-platform-delivery), which
uses the installed `ardents` command and performs its own artifact and Release checks.

## Ubuntu qualification candidate

On Linux amd64 with the repository Go toolchain, build the public inputs in a
fresh directory outside the checkout. Use a clean checkout at the recorded
commit. A failed build may leave partial files in its output directory.

```sh
python3 packaging/ubuntu-deb/candidate.py prepare "$release" "$generation" "$inputs"
(cd "$inputs" && sha256sum --strict --check INPUTS.sha256)
```

The manual **Ubuntu candidate** workflow performs two clean builds of
the dispatch commit and compares the outputs. Its archive contains the Endpoint,
the confined worker, the public resources and descriptor, plus the separately
delivered Custody executable. Keep Custody outside the Endpoint package.
Use the [qualification signing procedure](../../docs/operations/qualification-release.md#prepare-exact-public-inputs)
and the existing alpha bundle producer to assemble the signed Endpoint bundle.

To package an unpacked protected bundle, supply its manifest pin, a Debian
version, an unused absolute output path and the source commit timestamp.
The pin is the SHA-256 of the bundle's `SHA256SUMS` file. For participant
delivery obtain it through the established independent channel.

```sh
export SOURCE_DATE_EPOCH="$(git show -s --format=%ct HEAD)"
python3 packaging/ubuntu-deb/candidate.py package "$bundle" "$manifest_pin" "$deb_version" "$deb_path"
sha256sum "$deb_path"
```

Use the same package digest in the Ubuntu 22.04, 24.04 and 26.04 guest runs.
Record the guest release, kernel and systemd versions alongside package and
installed-service results. Bootstrap acceptance precedes installed execution.


For the Debian CI operation, select the GitHub release tag matching the protected
release identity. That release must already contain the public asset
`ubuntu-bundle.tar.gz`. Supply its SHA-256, the accepted manifest SHA-256 and
the Debian version in the dispatch form. The job retains `ardents.deb` and its
checksum as a workflow artifact. The local packaging command above also works
before publishing a release asset.
