# -----------------------------------------------------------------
# Builder
# -----------------------------------------------------------------
FROM golang:1.27-alpine3.24 AS builder
ARG VERSION

ADD ./ /src

WORKDIR /src
ENV CGO_ENABLED=0
RUN go build -ldflags="-s -w -X main.version=${VERSION}" -o /usr/bin/ridlfmt .

# -----------------------------------------------------------------
# Runner
# -----------------------------------------------------------------
FROM alpine:3.24

ENV TZ=UTC

COPY --from=builder /usr/bin/ridlfmt /usr/bin/

ENTRYPOINT ["/usr/bin/ridlfmt"]
