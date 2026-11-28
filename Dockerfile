# The image of section 10.1, item 8. Run it with:
#   docker run -p 127.0.0.1:8740:8740 -v ~/.cloud-cost-detective:/data ghcr.io/pangan21/cloud-cost-detective

# Each base image has a digest, so that a build always uses the same image. Dependabot updates the digests.

# The web UI is the same on each platform, so it builds on the platform of the builder.
FROM --platform=$BUILDPLATFORM node:24-bookworm-slim@sha256:873f586f3794f52281bd039bf02c048a0be08fde619338f9941bad1eb6b34530 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# The DuckDB driver needs cgo, so this stage must run on the target platform.
FROM golang:1.25-bookworm@sha256:3b4a11519ad929d1e1d261a12cff056f0c85b735253d7d861346b9c6f8b36437 AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist/ web/dist/
RUN CGO_ENABLED=1 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/ccd ./cmd/ccd
# The workspaces are in ~/.cloud-cost-detective, so this link puts them in /data.
RUN mkdir -p /out/fs/data /out/fs/home/nonroot && ln -s /data /out/fs/home/nonroot/.cloud-cost-detective

# The cc image has the C++ runtime of DuckDB, CA certificates, and the nonroot user (UID 65532).
FROM gcr.io/distroless/cc-debian12:nonroot@sha256:9dac0a79194e45a7da0158a9c6da57b217585af0786db3845d1f0ec1a0dd182f
COPY --from=build /out/ccd /usr/local/bin/ccd
COPY LICENSE THIRD_PARTY_NOTICES.md /usr/share/doc/ccd/
COPY --from=build --chown=65532:65532 /out/fs/ /
ENV HOME=/home/nonroot \
    CCD_SECRET_STORE=file
USER 65532:65532
VOLUME /data
EXPOSE 8740
ENTRYPOINT ["/usr/local/bin/ccd"]
CMD ["start", "--host", "0.0.0.0", "--no-browser"]
