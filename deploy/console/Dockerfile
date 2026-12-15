# The Console's image: its page built by Vite and its server by Go, each
# in a stage of its own, run from a final image holding the two and
# nothing else, as a user who is not root.
#
# Usually built and run through compose.yaml. To build it alone, from the
# repository's root:
#
#   docker build -f deploy/console/Dockerfile --build-arg VERSION=v0.4.0 -t openskydive-console .
#
# Each base image is named by its tag and pinned by its digest, so a tag
# moved to another image changes nothing here until the digest is changed
# by hand, as a dependency is updated.

# 1. The page: the React app built by Vite into /src/web/dist. The
# package files go first, so Docker reuses the npm install layer until
# they change.
FROM node:24-alpine@sha256:116b800c3754b440ee0aa3ed2f20f5bf3d99a554bfd9adeea09ea8017f6e85f5 AS page
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# 2. The server: the console program, with no cgo so it runs on an image
# with no C library, stamped with VERSION. go.mod goes first for the same
# reason as the package files above.
FROM golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${VERSION}" -o /console ./cmd/console

# 3. The final image: the program and the page alone, no shell, run as
# the "nonroot" user. The Console listens on every address inside the
# container and serves the page from /web; its other settings come from
# the environment (compose.yaml).
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=server /console /console
COPY --from=page /src/web/dist /web
ENV CONSOLE_ADDR=0.0.0.0:8000 CONSOLE_WEB=/web
EXPOSE 8000
ENTRYPOINT ["/console", "serve"]
