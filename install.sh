#!/bin/sh
# Install prebuilt ezh binaries from GitHub Releases.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/DmitriiTrifonov/ezh/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/DmitriiTrifonov/ezh/main/install.sh | sh -s -- --version v0.1.28
#
# Environment variables:
#   EZH_VERSION      Tag or version to install (default: latest)
#   EZH_INSTALL_DIR  Destination directory for the binary (default: ~/.local/bin)
#   EZH_REPO         GitHub repository in owner/name form (default: DmitriiTrifonov/ezh)
#   EZH_RELEASE_URL  Override base download URL (for mirrors or testing)

set -eu

REPO="${EZH_REPO:-DmitriiTrifonov/ezh}"
VERSION="${EZH_VERSION:-latest}"
INSTALL_DIR="${EZH_INSTALL_DIR:-}"
RELEASE_URL="${EZH_RELEASE_URL:-}"
VERIFY=1

usage() {
	cat <<'EOF'
Install ezh from GitHub Releases.

Usage:
  install.sh [options]

Options:
  -v, --version <ver>   Install a specific version (e.g. v0.1.28 or 0.1.28). Default: latest
  -b, --bin-dir <dir>   Directory to install the binary into. Default: ~/.local/bin
      --no-verify       Skip SHA-256 checksum verification
  -h, --help            Show this help message

Environment:
  EZH_VERSION           Same as --version
  EZH_INSTALL_DIR       Same as --bin-dir
  EZH_REPO              Override GitHub repo (default: DmitriiTrifonov/ezh)
  EZH_RELEASE_URL       Override base download URL for release assets
EOF
}

say() {
	printf '%s\n' "$*"
}

err() {
	printf 'error: %s\n' "$*" >&2
	exit 1
}

need_cmd() {
	if ! command -v "$1" >/dev/null 2>&1; then
		err "required command not found: $1"
	fi
}

parse_args() {
	while [ "$#" -gt 0 ]; do
		case "$1" in
			-v|--version)
				[ "$#" -ge 2 ] || err "$1 requires a value"
				VERSION="$2"
				shift 2
				;;
			-b|--bin-dir)
				[ "$#" -ge 2 ] || err "$1 requires a value"
				INSTALL_DIR="$2"
				shift 2
				;;
			--no-verify)
				VERIFY=0
				shift
				;;
			-h|--help)
				usage
				exit 0
				;;
			*)
				err "unknown argument: $1 (run with --help for usage)"
				;;
		esac
	done
}

detect_platform() {
	os_raw="$(uname -s)"
	case "$os_raw" in
		Linux)  OS="linux" ;;
		Darwin) OS="darwin" ;;
		MINGW*|MSYS*|CYGWIN*)
			err "native Windows is not supported; install ezh inside WSL"
			;;
		*)
			err "unsupported operating system: $os_raw (supported: Linux, macOS)"
			;;
	esac

	arch_raw="$(uname -m)"
	# Prefer native arm64 binary when running under Rosetta 2 on Apple Silicon.
	if [ "$OS" = "darwin" ] && [ "$arch_raw" = "x86_64" ]; then
		if [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" = "1" ]; then
			arch_raw="arm64"
		fi
	fi

	case "$arch_raw" in
		x86_64|amd64)  ARCH="amd64" ;;
		aarch64|arm64) ARCH="arm64" ;;
		*)
			err "unsupported architecture: $arch_raw (supported: amd64, arm64)"
			;;
	esac
}

download() {
	url="$1"
	dest="$2"
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 --retry-delay 1 -o "$dest" "$url"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$dest" "$url"
	else
		err "either curl or wget is required to download ezh"
	fi
}

resolve_version() {
	if [ "$VERSION" = "latest" ] || [ -z "$VERSION" ]; then
		if [ -n "$RELEASE_URL" ]; then
			err "EZH_RELEASE_URL requires an explicit version (--version or EZH_VERSION)"
		fi

		tag=""
		if command -v curl >/dev/null 2>&1; then
			effective_url="$(curl -fsSL -o /dev/null -w '%{url_effective}' "https://github.com/${REPO}/releases/latest" 2>/dev/null || true)"
			case "$effective_url" in
				*/releases/tag/*)
					tag="${effective_url##*/releases/tag/}"
					;;
			esac
		fi

		if [ -z "$tag" ]; then
			api_tmp="$WORK_DIR/latest.json"
			download "https://api.github.com/repos/${REPO}/releases/latest" "$api_tmp" \
				|| err "failed to determine latest release from github.com/${REPO}"
			tag="$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$api_tmp" | head -n 1)"
		fi

		[ -n "$tag" ] || err "no published GitHub release found for ${REPO}"
		TAG="$tag"
	else
		case "$VERSION" in
			v*) TAG="$VERSION" ;;
			*)  TAG="v$VERSION" ;;
		esac
	fi

	VER="${TAG#v}"
	[ -n "$VER" ] || err "invalid version: $VERSION"
}

sha256_file() {
	file="$1"
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$file" | awk '{print $1}'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$file" | awk '{print $1}'
	elif command -v openssl >/dev/null 2>&1; then
		openssl dgst -sha256 "$file" | awk '{print $NF}'
	else
		err "cannot verify checksum: none of sha256sum, shasum, or openssl is installed (pass --no-verify to skip)"
	fi
}

verify_checksum() {
	archive_path="$1"
	archive_name="$2"
	checksums_path="$3"

	expected="$(awk -v name="$archive_name" '$2 == name || $2 == "*" name { print $1; exit }' "$checksums_path")"
	[ -n "$expected" ] || err "checksum for ${archive_name} not found in checksums.txt"

	actual="$(sha256_file "$archive_path")"
	if [ "$actual" != "$expected" ]; then
		err "checksum mismatch for ${archive_name}: expected ${expected}, got ${actual}"
	fi
}

in_path() {
	dir="$1"
	case ":${PATH:-}:" in
		*":${dir}:"*) return 0 ;;
		*) return 1 ;;
	esac
}

main() {
	parse_args "$@"
	need_cmd tar
	need_cmd awk
	need_cmd sed
	detect_platform

	if [ -z "$INSTALL_DIR" ]; then
		[ -n "${HOME:-}" ] || err "HOME is not set; specify --bin-dir or EZH_INSTALL_DIR"
		INSTALL_DIR="${HOME}/.local/bin"
	fi

	tmp_root="${TMPDIR:-/tmp}"
	tmp_root="${tmp_root%/}"
	WORK_DIR="$(mktemp -d "${tmp_root}/ezh-install.XXXXXX")"
	trap 'rm -rf "$WORK_DIR"' EXIT INT TERM

	resolve_version

	archive_name="ezh_${VER}_${OS}_${ARCH}.tar.gz"
	if [ -n "$RELEASE_URL" ]; then
		base_url="${RELEASE_URL%/}"
	else
		base_url="https://github.com/${REPO}/releases/download/${TAG}"
	fi

	archive_path="$WORK_DIR/$archive_name"
	say "Downloading ezh ${TAG} (${OS}/${ARCH})..."
	download "${base_url}/${archive_name}" "$archive_path" \
		|| err "failed to download ${base_url}/${archive_name}"

	if [ "$VERIFY" -eq 1 ]; then
		checksums_path="$WORK_DIR/checksums.txt"
		download "${base_url}/checksums.txt" "$checksums_path" \
			|| err "failed to download ${base_url}/checksums.txt"
		verify_checksum "$archive_path" "$archive_name" "$checksums_path"
	fi

	extract_dir="$WORK_DIR/extract"
	mkdir -p "$extract_dir"
	tar -xzf "$archive_path" -C "$extract_dir"

	bin_src=""
	if [ -f "$extract_dir/ezh" ]; then
		bin_src="$extract_dir/ezh"
	else
		bin_src="$(find "$extract_dir" -maxdepth 2 -type f -name ezh | head -n 1)"
	fi
	[ -n "$bin_src" ] && [ -f "$bin_src" ] || err "ezh binary not found inside ${archive_name}"

	mkdir -p "$INSTALL_DIR"
	tmp_dest="${INSTALL_DIR}/.ezh.tmp.$$"
	cp "$bin_src" "$tmp_dest"
	chmod 0755 "$tmp_dest"
	mv -f "$tmp_dest" "${INSTALL_DIR}/ezh"

	installed_ver="$("${INSTALL_DIR}/ezh" version 2>/dev/null || echo "ezh ${TAG}")"
	say "Installed ${installed_ver} to ${INSTALL_DIR}/ezh"

	if ! in_path "$INSTALL_DIR"; then
		say ""
		say "Note: ${INSTALL_DIR} is not in your PATH. Add it to your shell profile:"
		say "  export PATH=\"${INSTALL_DIR}:\$PATH\""
	fi
}

main "$@"
