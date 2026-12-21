#!/bin/sh
set -eu

fail() {
	printf 'release: %s\n' "$1" >&2
	exit 1
}

require_tool() {
	if ! command -v "$1" >/dev/null 2>&1; then
		fail "missing $1; install it and run this command again"
	fi
}

check_builder() {
	require_tool docker
	if ! docker buildx version >/dev/null 2>&1; then
		fail "Docker Buildx is unavailable; install or enable the Docker Buildx plugin"
	fi
	if ! builder_info=$(docker buildx inspect --bootstrap 2>&1); then
		fail "Docker Buildx builder is unavailable: $builder_info"
	fi
	for platform in linux/amd64 linux/arm64; do
		if ! printf '%s\n' "$builder_info" | grep -q "$platform"; then
			fail "the active Buildx builder does not support $platform; enable QEMU emulation or configure a builder with this platform"
		fi
	done
}

mode=${1:-}
case "$mode" in
snapshot)
	require_tool goreleaser
	check_builder
	goreleaser check
	goreleaser release --snapshot --clean
	version=$(git describe --tags --always --dirty)
	mkdir -p dist
	docker buildx build \
		--platform linux/amd64,linux/arm64 \
		--tag "ghcr.io/fpawel/kudoretro:$version" \
		--build-arg "VERSION=$version" \
		--output type=oci,dest=dist/kudoretro-snapshot.oci.tar .
	;;
publish)
	if [ -n "$(git status --porcelain --untracked-files=normal)" ]; then
		fail "the working tree is not clean; commit or remove all changes before releasing"
	fi
	tag=$(git describe --exact-match --tags 2>/dev/null || true)
	case "$tag" in
		v[0-9]*.[0-9]*.[0-9]*) ;;
		*) fail "HEAD must be tagged with a version such as v0.1.0" ;;
	esac
	if [ -z "${GITHUB_TOKEN:-}" ]; then
		fail "GITHUB_TOKEN is not set; provide a token with repository contents and packages write access"
	fi
	require_tool goreleaser
	require_tool gh
	check_builder
	if ! username=$(GH_TOKEN="$GITHUB_TOKEN" gh api user --jq .login 2>/dev/null); then
		fail "GITHUB_TOKEN could not identify a GitHub account; check the token and its repository access"
	fi
	if ! printf '%s' "$GITHUB_TOKEN" | docker login ghcr.io --username "$username" --password-stdin >/dev/null 2>&1; then
		fail "GHCR login failed; check GITHUB_TOKEN and its packages:write permission"
	fi
	goreleaser check
	version=${tag#v}
	major_minor=$(printf '%s\n' "$version" | awk -F. '{ print $1 "." $2 }')
	release_notes="docs/release-notes-$tag.md"
	if [ -f "$release_notes" ]; then
		goreleaser release --clean --release-notes "$release_notes"
	else
		goreleaser release --clean
	fi
	docker buildx build \
		--platform linux/amd64,linux/arm64 \
		--tag "ghcr.io/fpawel/kudoretro:$version" \
		--tag "ghcr.io/fpawel/kudoretro:$major_minor" \
		--tag ghcr.io/fpawel/kudoretro:latest \
		--build-arg "VERSION=$version" \
		--push .
	;;
*)
	fail "usage: scripts/release.sh snapshot|publish"
	;;
esac
