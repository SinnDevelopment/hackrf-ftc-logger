# hackrf-ftc-logger — build, test, run.
#
# Pure Go, no hardware and no cgo: it only talks HTTP to a hackrf-logger and
# WebSocket to an FTC Scorekeeper, so it builds and runs anywhere (including on
# the scorekeeper host itself).

APP     := hackrf-ftc-logger
MOCK    := mock-ftc-stream
GOFLAGS :=
export CGO_ENABLED := 0

.PHONY: all build build-app build-mock test vet fmt fmtcheck run run-mock clean install tidy

all: fmtcheck vet test build

build: build-app build-mock

build-app:
	go build $(GOFLAGS) -o $(APP) ./cmd/hackrf-ftc-logger

# Dev-only mock FTC Scorekeeper stream for testing offline.
build-mock:
	go build $(GOFLAGS) -o $(MOCK) ./cmd/mock-ftc-stream

test:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

fmtcheck:
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then echo "Needs gofmt:"; echo "$$unformatted"; exit 1; fi

# Run it (set FTC_HOST and EVENT, e.g. make run FTC_HOST=10.0.0.5 EVENT=USCMP).
run: build-app
	./$(APP) -ftc-host $(FTC_HOST) -event $(EVENT)

# Run the mock stream (ws://localhost:8099/...) to exercise the app offline.
run-mock: build-mock
	./$(MOCK)

tidy:
	go mod tidy

install: build-app
	install -m 0755 $(APP) /usr/local/bin/$(APP)

clean:
	rm -f $(APP) $(MOCK)
	rm -rf dist
