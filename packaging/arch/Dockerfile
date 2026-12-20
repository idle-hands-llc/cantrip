# Not built: the release scripts read their images from here so Dependabot can move them forward
# through reviewed PRs.

# Checks that Arch's own release pipeline signed the Arch image before a build uses it.
FROM ghcr.io/sigstore/cosign/cosign:v3.1.7 AS cosign

# Builds and checks the release package. Arch publishes each image build under its own dated tag.
FROM ghcr.io/archlinux/archlinux:base-20261220.0.641360
