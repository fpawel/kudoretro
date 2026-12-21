FROM golang:1.27.5-alpine AS build

WORKDIR /src
ARG VERSION=dev
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/kudoretro ./cmd/kudoretro
RUN mkdir -p /out/data && chown 65532:65532 /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build --chown=65532:65532 /out/kudoretro /usr/local/bin/kudoretro
COPY --from=build --chown=65532:65532 /out/data /data

ENV HTTP_ADDR=:8080
ENV HTTPS_ADDR=:8443
ENV DATABASE_PATH=/data/kudoretro.db
EXPOSE 8080 8443
ENTRYPOINT ["/usr/local/bin/kudoretro"]
