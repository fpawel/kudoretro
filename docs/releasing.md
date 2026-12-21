# Releasing

Releases are created manually from a clean checkout. GitHub Actions do not publish release assets or container images.

1. Update `CHANGELOG.md` and the release notes when needed.
2. Create and push an annotated version tag, for example `git tag -a v0.1.0 -m "Release v0.1.0"` followed by `git push origin v0.1.0`.
3. Set `GITHUB_TOKEN` to a classic personal access token with `repo` and `write:packages` scopes. Fine-grained tokens do not authenticate to GHCR.
4. Run `make release` from the clean commit at the tag.
5. After the first image is published, set the `kudoretro` package visibility to public in the GitHub Packages settings.

`make release` checks the tag, working tree, GoReleaser, Docker Buildx platforms, and GHCR login before publishing. It uploads the platform archives and `checksums.txt` to the GitHub Release, then pushes Linux amd64 and arm64 container images tagged with the version without `v` (for example `0.1.0`), the major.minor version (`0.1`), and `latest`. If `docs/release-notes-<tag>.md` exists, it uses that file as the release body.

Run `make release-snapshot` to build the archives and a local OCI image without creating a GitHub Release or pushing an image. Import the image with `docker load -i dist/kudoretro-snapshot.oci.tar` to test it locally.
