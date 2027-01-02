FROM golang:1.27-bookworm AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY main.go ./
COPY internal ./internal
RUN go build -o /whyslow .

# The test suite: `docker compose -f test/linux/compose.yaml run --build --rm -T test`
FROM build AS test
CMD ["go", "test", "./..."]

FROM debian:bookworm-slim AS run

# python3 is the dev server that scenario.sh starts
RUN apt-get update && apt-get install -y --no-install-recommends python3 && rm -rf /var/lib/apt/lists/*

# A regular user, so the "your processes" logic applies like on a desktop
RUN useradd --create-home dev
USER dev
WORKDIR /home/dev

COPY --chown=dev test/linux/scenario.sh scenario.sh
COPY --from=build /whyslow /usr/local/bin/whyslow

ENTRYPOINT ["./scenario.sh"]
CMD ["whyslow", "list"]
