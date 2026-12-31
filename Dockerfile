# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183

# The Go stage runs on the builder's own platform and cross-compiles, so no emulation is needed for any of the images.
# Each image by its digest as well as its tag: a tag can be moved to other contents, a digest can't.
FROM --platform=$BUILDPLATFORM golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH TARGETVARIANT
# GOARM is the 7 of linux/arm/v7, and empty for the others. -trimpath and -ldflags as the documented build; the
# default.pgo next to main.go, where there is one, is picked up by go build by itself.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags='-s -w' -o /out/cahier . \
 && mkdir /out/data

# Nothing but the program and an empty data folder for the user it runs as, and for that user alone: COPY makes the
# folder anew, so --chmod gives its mode. Cahier opens no connection of its own, so it needs no certificates; the time
# zones are in the program.
FROM scratch
ARG VERSION=dev
ARG REVISION=
ARG CREATED=
LABEL org.opencontainers.image.title="Cahier" \
      org.opencontainers.image.description="A notebook of Markdown files: one binary, every note a .md file, served as an installable web app" \
      org.opencontainers.image.source="https://github.com/Stouthart/Cahier" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.revision="$REVISION" \
      org.opencontainers.image.created="$CREATED"
COPY --from=build --chown=65532:65532 --chmod=700 /out/data /data
COPY --from=build /out/cahier /cahier
USER 65532:65532
# The program's own default data folder is then /data: the password, the sessions, Claude's key and the notes folder,
# which a first start makes with the welcome note in it.
WORKDIR /data
VOLUME /data
EXPOSE 8792
ENTRYPOINT ["/cahier"]
