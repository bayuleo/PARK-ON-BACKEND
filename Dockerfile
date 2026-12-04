# Build binary parkon, lalu jalankan di image minimal tanpa shell.
FROM golang:1.24 AS build
WORKDIR /src
COPY go.mod go.sum* ./
COPY . .
# go.sum belum di-commit pada versi pertama repo; setelah di-commit, baris ini tidak melakukan apa-apa.
RUN [ -f go.sum ] || go mod tidy
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/parkon ./cmd/parkon

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/parkon /parkon
USER nonroot
ENTRYPOINT ["/parkon"]
CMD ["api"]
