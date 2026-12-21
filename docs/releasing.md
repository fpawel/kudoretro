# Releasing

Releases are created manually from a clean checkout. GitHub Actions do not publish release assets or container images.

1. Update `CHANGELOG.md` and the release notes when needed.
2. Create and push an annotated version tag, for example `git tag -a v0.1.0 -m "Release v0.1.0"` followed by `git push origin v0.1.0`.
3. Make sure `GITHUB_TOKEN` is set in the shell. It needs repository contents write permission and GitHub Packages write permission. The release command uses this token to find the registry username.
4. Run `make release` from the clean commit at the tag.
5. After the first image is published, set the `kudoretro` package visibility to public in the GitHub Packages settings.

`make release` checks the tag, working tree, GoReleaser, Docker Buildx platforms, and GHCR login before publishing. It uploads the platform archives and `checksums.txt` to the GitHub Release, then pushes Linux amd64 and arm64 container images tagged with the version tag, major.minor, and `latest`. For `v0.1.0`, it uses `docs/release-notes-v0.1.0.md` as the release body.

Run `make release-snapshot` to build the archives and a local OCI image without creating a GitHub Release or pushing an image. Import the image with `docker load -i dist/kudoretro-snapshot.oci.tar` to test it locally.
