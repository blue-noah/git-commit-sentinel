#!/bin/sh
# Installs git-commit-sentinel on macOS or Linux: detects OS/arch,
# downloads the matching release binary, verifies its checksum, and puts
# it on PATH. No Go toolchain, no gh CLI, no sudo required.
#
# Usage:
#   curl --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/blue-noah/git-commit-sentinel/main/scripts/install.sh | sh
#
# Env overrides (set them on `sh`, after the pipe: `curl ... | GIT_COMMIT_SENTINEL_VERSION=v0.0.1 sh`):
#   GIT_COMMIT_SENTINEL_VERSION=v0.0.1        install a specific release (default: latest)
#   GIT_COMMIT_SENTINEL_INSTALL_DIR=/some/dir install location (default: $HOME/.local/bin)
#   GIT_COMMIT_SENTINEL_DEBUG=1               trace every command (set -x)
set -eu
case "${GIT_COMMIT_SENTINEL_DEBUG:-0}" in 0 | "") ;; *) set -x ;; esac

REPO="blue-noah/git-commit-sentinel"
INSTALL_DIR="${GIT_COMMIT_SENTINEL_INSTALL_DIR:-$HOME/.local/bin}"
VERSION="${GIT_COMMIT_SENTINEL_VERSION:-}"

os="$(uname -s)"
arch="$(uname -m)"

case "$os" in
	Darwin) goos="darwin" ;;
	Linux) goos="linux" ;;
	*)
		echo "error: unsupported OS: $os (macOS and Linux only; for Windows use install.ps1)" >&2
		exit 1
		;;
esac

case "$arch" in
	arm64 | aarch64) goarch="arm64" ;;
	x86_64 | amd64) goarch="amd64" ;;
	*)
		echo "error: unsupported architecture: $arch" >&2
		exit 1
		;;
esac

if [ "$goos" = "darwin" ] && [ "$goarch" = "amd64" ]; then
	# A shell running under Rosetta reports x86_64 on Apple Silicon too;
	# the arm64 build runs there natively.
	if [ "$(sysctl -n hw.optional.arm64 2>/dev/null)" = "1" ]; then
		goarch="arm64"
	else
		cat >&2 <<-'EOF'
			error: Intel Macs are not supported.
			git-commit-sentinel is published for Apple Silicon Macs (arm64) only,
			so there is no binary to install on this machine.
		EOF
		exit 1
	fi
fi

if [ -z "$VERSION" ]; then
	echo "==> looking up the latest release"
	if ! latest="$(curl --proto '=https' --tlsv1.2 -fsSL "https://api.github.com/repos/${REPO}/releases/latest")"; then
		echo "error: could not reach the GitHub API to find the latest release (offline, a proxy, or its rate limit); set GIT_COMMIT_SENTINEL_VERSION=vX.Y.Z to skip this step" >&2
		exit 1
	fi
	VERSION="$(printf '%s\n' "$latest" | grep -m1 '"tag_name"' | sed -E 's/.*"tag_name": *"([^"]+)".*/\1/')"
fi
if [ -z "$VERSION" ]; then
	echo "error: the GitHub API answer has no release version; set GIT_COMMIT_SENTINEL_VERSION=vX.Y.Z" >&2
	exit 1
fi

version_num="${VERSION#v}"
VERSION="v${version_num}"
file="git-commit-sentinel-${version_num}-${goos}-${goarch}"
base_url="https://github.com/${REPO}/releases/download/${VERSION}"

echo "==> installing git-commit-sentinel ${VERSION} (${goos}/${goarch})"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

echo "==> downloading $file"
if ! curl --proto '=https' --tlsv1.2 -fsSL -o "$tmp/$file" "$base_url/$file" ||
	! curl --proto '=https' --tlsv1.2 -fsSL -o "$tmp/SHA256SUMS.txt" "$base_url/SHA256SUMS.txt"; then
	echo "error: could not download $file from release $VERSION (does that release exist?)" >&2
	exit 1
fi

echo "==> verifying checksum"
if ! (
	cd "$tmp"
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum --ignore-missing -c SHA256SUMS.txt
	else
		shasum -a 256 --ignore-missing -c SHA256SUMS.txt
	fi
); then
	echo "error: checksum of $file does not match SHA256SUMS.txt of release $VERSION: the download is corrupt or was altered, nothing was installed" >&2
	exit 1
fi

chmod +x "$tmp/$file"
if ! mkdir -p "$INSTALL_DIR" || ! mv "$tmp/$file" "$INSTALL_DIR/git-commit-sentinel"; then
	echo "error: could not write $INSTALL_DIR/git-commit-sentinel (permissions?); set GIT_COMMIT_SENTINEL_INSTALL_DIR to a directory you own" >&2
	exit 1
fi
echo "==> installed to $INSTALL_DIR/git-commit-sentinel"

# Idempotent PATH check: do nothing if already on PATH; otherwise add it
# to the detected shell's rc file, but only if that file doesn't already
# reference INSTALL_DIR (so re-running this script never duplicates it).
case ":$PATH:" in
	*":$INSTALL_DIR:"*)
		echo "==> $INSTALL_DIR is already on PATH"
		;;
	*)
		shell_name="$(basename "${SHELL:-}")"
		rc=""
		line=""
		case "$shell_name" in
			zsh)
				rc="$HOME/.zshrc"
				line="export PATH=\"$INSTALL_DIR:\$PATH\""
				;;
			bash)
				# macOS terminals start bash as a login shell, which reads
				# the first of .bash_profile/.bash_login/.profile that exists
				# and never .bashrc. Creating .bash_profile only when none
				# exists avoids shadowing an existing .profile.
				if [ "$goos" = "darwin" ]; then
					rc="$HOME/.bash_profile"
					for f in "$HOME/.bash_profile" "$HOME/.bash_login" "$HOME/.profile"; do
						if [ -f "$f" ]; then
							rc="$f"
							break
						fi
					done
				else
					rc="$HOME/.bashrc"
				fi
				line="export PATH=\"$INSTALL_DIR:\$PATH\""
				;;
			fish)
				rc="$HOME/.config/fish/config.fish"
				line="fish_add_path $INSTALL_DIR"
				;;
		esac

		if [ -n "$rc" ]; then
			if [ -f "$rc" ] && grep -qF "$INSTALL_DIR" "$rc" 2>/dev/null; then
				echo "==> $rc already references $INSTALL_DIR, leaving it as is"
			else
				mkdir -p "$(dirname "$rc")"
				printf '\n%s\n' "$line" >>"$rc"
				echo "==> added $INSTALL_DIR to PATH in $rc — restart your shell, or run: source $rc"
			fi
		else
			echo "==> add $INSTALL_DIR to your PATH manually (couldn't detect your shell)"
		fi
		;;
esac

echo
echo "==> next: git-commit-sentinel setup"
