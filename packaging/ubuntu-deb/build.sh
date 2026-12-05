#!/bin/sh
set -eu

: "${ARDENTS_PACKAGE_VERSION:?ARDENTS_PACKAGE_VERSION is required}"
: "${ARDENTS_PACKAGE_PROGRAM:?ARDENTS_PACKAGE_PROGRAM is required}"
: "${ARDENTS_PACKAGE_STATIC_ROOT:?ARDENTS_PACKAGE_STATIC_ROOT is required}"
: "${ARDENTS_PACKAGE_OUTPUT:?ARDENTS_PACKAGE_OUTPUT is required}"

case "$ARDENTS_PACKAGE_VERSION" in
  *[!0-9A-Za-z.+:~-]* | '') echo "invalid Debian package version" >&2; exit 2 ;;
esac
case "$ARDENTS_PACKAGE_OUTPUT" in
  /*) ;;
  *) echo "ARDENTS_PACKAGE_OUTPUT must be absolute" >&2; exit 2 ;;
esac

output_name=$(basename -- "$ARDENTS_PACKAGE_OUTPUT")
output_parent_path=$(dirname -- "$ARDENTS_PACKAGE_OUTPUT")
case "$output_name" in
  '' | . | .. | */*) echo "ARDENTS_PACKAGE_OUTPUT must name a package file" >&2; exit 2 ;;
esac
if [ ! -d "$output_parent_path" ] || [ -L "$output_parent_path" ]; then
  echo "package output parent must be a direct existing directory" >&2
  exit 2
fi
output_parent=$(CDPATH= cd -P -- "$output_parent_path" && pwd -P)
exec 9<"$output_parent"
output_parent_fd=/proc/self/fd/9
if [ ! -d "$output_parent_fd" ]; then
  echo "package output parent descriptor is unavailable" >&2
  exit 2
fi
if [ "$(stat -Lc '%u' -- "$output_parent_fd")" != "$(id -u)" ]; then
  echo "package output parent must be owned by the builder" >&2
  exit 2
fi
output_parent_mode=$(stat -Lc '%A' -- "$output_parent_fd")
case "$output_parent_mode" in
  ?????w???? | ????????w?)
    echo "package output parent must not be group or other writable" >&2
    exit 2
    ;;
esac
output_parent_identity=$(stat -Lc '%d:%i' -- "$output_parent_fd")
if [ "$(stat -Lc '%d:%i' -- "$output_parent")" != "$output_parent_identity" ]; then
  echo "package output parent changed while it was opened" >&2
  exit 2
fi
package_output="$output_parent_fd/$output_name"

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

umask 077
package_stage=''
package_output_stage=''
cleanup() {
  if [ -n "$package_stage" ]; then
    rm -rf "$package_stage"
  fi
  if [ -n "$package_output_stage" ]; then
    rm -f -- "$package_output_stage"
  fi
}
trap cleanup EXIT HUP INT TERM
package_stage=$(mktemp -d "${TMPDIR:-/tmp}/ardents-ubuntu-deb.XXXXXX")
package_output_stage=$(mktemp "$output_parent_fd/.${output_name}.XXXXXX")

static_destination="$package_stage/usr/share/ardents/enrollment/$ARDENTS_PACKAGE_VERSION"
mkdir -p "$package_stage/DEBIAN" "$package_stage/usr/bin" "$package_stage/usr/lib/ardents" "$static_destination"
printf 'Package: ardents\nVersion: %s\nSection: net\nPriority: optional\nArchitecture: amd64\nMaintainer: Ardents Network <noreply@invalid>\nDescription: Ardents Endpoint (closed alpha)\n' "$ARDENTS_PACKAGE_VERSION" > "$package_stage/DEBIAN/control"
install -m 0755 "$ARDENTS_PACKAGE_PROGRAM" "$package_stage/usr/lib/ardents/ardents"
printf '%s\n' '#!/bin/sh' 'exec /usr/lib/ardents/ardents "$@"' > "$package_stage/usr/bin/ardents"
chmod 0755 "$package_stage/usr/bin/ardents"

for source in "$ARDENTS_PACKAGE_STATIC_ROOT"/*; do
  name=$(basename "$source")
  case "$name" in
    '' | *[!A-Za-z0-9._-]*) echo "package static root has an invalid entry name" >&2; exit 2 ;;
  esac
  if [ ! -f "$source" ] || [ -L "$source" ]; then
    echo "package static root has an invalid entry" >&2
    exit 2
  fi
  install -m 0644 "$source" "$static_destination/$name"
done

dpkg-deb --build --root-owner-group "$package_stage" "$package_output_stage"
if [ ! -f "$package_output_stage" ] || [ -L "$package_output_stage" ]; then
  echo "dpkg-deb did not produce a direct package file" >&2
  exit 2
fi
if [ "$(stat -Lc '%d:%i' -- "$output_parent")" != "$output_parent_identity" ]; then
  echo "package output parent changed during build" >&2
  exit 2
fi
if ! ln -- "$package_output_stage" "$package_output"; then
  echo "package output appeared during publication" >&2
  exit 2
fi
if [ "$(stat -Lc '%d:%i' -- "$output_parent")" != "$output_parent_identity" ]; then
  rm -f -- "$package_output"
  echo "package output parent changed during publication" >&2
  exit 2
fi
sync -f "$output_parent_fd"
rm -f -- "$package_output_stage"
package_output_stage=''
