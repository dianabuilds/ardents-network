#!/bin/sh
set -eu

repository=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)

: "${ARDENTS_PACKAGE_VERSION:?ARDENTS_PACKAGE_VERSION is required}"
pinned_bundle=false
if [ -n "${ARDENTS_PACKAGE_BUNDLE:-}" ]; then
  pinned_bundle=true
  : "${ARDENTS_PACKAGE_MANIFEST_SHA256:?manifest pin required for a protected bundle}"
  ARDENTS_PACKAGE_STATIC_ROOT=$ARDENTS_PACKAGE_BUNDLE
else
  : "${ARDENTS_PACKAGE_PROGRAM:?ARDENTS_PACKAGE_PROGRAM is required}"
  : "${ARDENTS_PACKAGE_STATIC_ROOT:?ARDENTS_PACKAGE_STATIC_ROOT is required}"
  if [ -n "${ARDENTS_PACKAGE_MANIFEST_SHA256:-}" ]; then
    echo "a manifest pin requires an unpacked protected bundle" >&2; exit 2
  fi
fi
: "${ARDENTS_PACKAGE_OUTPUT:?ARDENTS_PACKAGE_OUTPUT is required}"

case "$ARDENTS_PACKAGE_VERSION" in
  *[!0-9A-Za-z.+:~-]* | '') echo "invalid Debian package version" >&2; exit 2 ;;
esac
case "$ARDENTS_PACKAGE_OUTPUT" in
  /*) ;;
  *) echo "ARDENTS_PACKAGE_OUTPUT must be absolute" >&2; exit 2 ;;
esac

output_name=$(basename -- "$ARDENTS_PACKAGE_OUTPUT")
output_parent=$(dirname -- "$ARDENTS_PACKAGE_OUTPUT")
case "$output_name" in
  '' | . | .. | */*) echo "ARDENTS_PACKAGE_OUTPUT must name a package file" >&2; exit 2 ;;
esac
if [ ! -d "$output_parent" ] || [ -L "$output_parent" ]; then
  echo "package output parent must be a direct existing directory" >&2
  exit 2
fi

# Keep the caller's directory for relative build inputs. Opening '.' after cd
# holds the actual output directory, never a re-resolved path to the parent.
exec 8<.
cd -P -- "$output_parent"
exec 9<.
cd -P -- /proc/self/fd/8
exec 8<&-
output_parent_fd=/proc/self/fd/9
if [ "$(stat -Lc '%u' -- "$output_parent_fd")" != "$(id -u)" ]; then
  echo "package output parent must be owned by the builder" >&2
  exit 2
fi
case $(stat -Lc '%A' -- "$output_parent_fd") in
  ?????w???? | ????????w?)
    echo "package output parent must not be group or other writable" >&2
    exit 2 ;;
esac
output_parent_identity=$(stat -Lc '%d:%i' -- "$output_parent_fd")
check_output_parent() {
  if [ -L "$output_parent" ] || [ "$(stat -Lc '%d:%i' -- "$output_parent")" != "$output_parent_identity" ]; then
    echo "package output parent changed" >&2
    return 1
  fi
}
check_output_parent
package_output="$output_parent_fd/$output_name"

endpoint_artifact=$(cd "$repository" && go run -buildvcs=false ./cmd/ardents-next enrollment artifact-name ardents linux-amd64)
if [ "$pinned_bundle" = true ]; then
  ARDENTS_PACKAGE_PROGRAM=$ARDENTS_PACKAGE_BUNDLE/$endpoint_artifact
fi
if [ ! -f "$ARDENTS_PACKAGE_PROGRAM" ] || [ -L "$ARDENTS_PACKAGE_PROGRAM" ]; then
  echo "package program must be a direct regular file" >&2
  exit 2
fi
if [ ! -d "$ARDENTS_PACKAGE_STATIC_ROOT" ] || [ -L "$ARDENTS_PACKAGE_STATIC_ROOT" ]; then
  echo "package static root must be a direct directory" >&2
  exit 2
fi
if [ ! -f "$ARDENTS_PACKAGE_STATIC_ROOT/SHA256SUMS" ] || [ ! -f "$ARDENTS_PACKAGE_STATIC_ROOT/RELEASE" ]; then
  echo "package static root lacks SHA256SUMS or RELEASE" >&2
  exit 2
fi
if [ -e "$package_output" ] || [ -L "$package_output" ]; then
  echo "refusing to overwrite package output" >&2
  exit 2
fi

package_stage=''
output_stage=''
cleanup() {
  if [ -n "$output_stage" ]; then
    rm -f -- "$output_stage/package.deb"
    rmdir -- "$output_stage"
  fi
  if [ -n "$package_stage" ]; then
    rm -rf -- "$package_stage"
  fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
package_stage=$(mktemp -d "${TMPDIR:-/tmp}/ardents-ubuntu-deb.XXXXXX")
output_stage=$(mktemp -d "$output_parent_fd/.ardents-deb.XXXXXX")

payload="$package_stage/payload"
static_destination="$payload/usr/share/ardents/enrollment/$ARDENTS_PACKAGE_VERSION"
mkdir -p "$payload/DEBIAN" "$payload/usr/bin" "$payload/usr/lib/ardents" "$static_destination"
printf 'Package: ardents\nVersion: %s\nSection: net\nPriority: optional\nArchitecture: amd64\nMaintainer: Ardents Network <noreply@invalid>\nDescription: Ardents Endpoint (closed alpha)\n' "$ARDENTS_PACKAGE_VERSION" > "$payload/DEBIAN/control"
for source in "$ARDENTS_PACKAGE_STATIC_ROOT"/* "$ARDENTS_PACKAGE_STATIC_ROOT"/.[!.]* "$ARDENTS_PACKAGE_STATIC_ROOT"/..?*; do
  [ -e "$source" ] || [ -L "$source" ] || continue
  name=$(basename "$source")
  case "$name" in
    '' | *[!A-Za-z0-9._@-]*) echo "package static root has an invalid entry name" >&2; exit 2 ;;
  esac
  if [ "$pinned_bundle" = true ] && [ "$name" = "$endpoint_artifact" ]; then
    continue
  fi
  if [ "$name" = "$endpoint_artifact" ] || [ ! -f "$source" ] || [ -L "$source" ]; then
    echo "package static root has an invalid entry" >&2
    exit 2
  fi
  install -m 0600 "$source" "$static_destination/$name"
done

# Verify the exact staged bytes as a private, single-link Enrollment snapshot.
# Only after validation assign the package's installation paths and modes.
if [ "$pinned_bundle" = true ]; then
  if [ ! -f "$static_destination/protected-endpoint.json" ] ||
     [ "$(sha256sum "$static_destination/SHA256SUMS" | cut -d ' ' -f 1)" != "$ARDENTS_PACKAGE_MANIFEST_SHA256" ]; then
    echo "expected a protected bundle matching the supplied manifest pin" >&2; exit 2
  fi
fi
program="$static_destination/$endpoint_artifact"
install -m 0700 "$ARDENTS_PACKAGE_PROGRAM" "$program"
(cd "$repository" && go run -buildvcs=false ./cmd/ardents-next enrollment check-candidate "$static_destination")
mv "$program" "$payload/usr/lib/ardents/ardents"
chmod 0755 "$payload/usr/lib/ardents/ardents"
chmod 0644 "$static_destination"/*
printf '%s\n' '#!/bin/sh' 'exec /usr/lib/ardents/ardents "$@"' > "$payload/usr/bin/ardents"
chmod 0755 "$payload/usr/bin/ardents"

# Package traversal modes must also work when the builder uses umask 077.
# The enclosing temporary directory keeps the build tree private.
find "$payload" -type d -exec chmod 0755 {} +
chmod 0644 "$payload/DEBIAN/control"
dpkg-deb --build --root-owner-group "$payload" "$output_stage/package.deb"
sync -- "$output_stage/package.deb"
check_output_parent
# -T requires the exact output leaf and rejects every existing destination.
ln -T -- "$output_stage/package.deb" "$package_output"
rm -- "$output_stage/package.deb"
rmdir -- "$output_stage"
output_stage=''
sync -- "$output_parent_fd"
check_output_parent
