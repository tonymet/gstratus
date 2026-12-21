BINARY := bin/gstratus
LDFLAGS := -s -w

.PHONY: all build specgen sync-specs test bench clean

all: specgen build

specgen:
	go run ./cmd/specgen -dir specs -out internal/specembed/gstratus.specs

sync-specs:
	go run ./cmd/specsync -manifest specs/manifest.json -out specs

build: specgen
	@mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/gstratus

test: specgen
	go test -race ./...

bench: build
	@echo "=== Binary Size ==="
	@stat -c '%n: %s bytes' $(BINARY)
	@echo "=== Cold Start (--help) ==="
	@for i in 1 2 3 4 5; do s=$$(date +%s%N); ./$(BINARY) --help >/dev/null; e=$$(date +%s%N); echo "$$(( (e - s) / 1000000 )) ms"; done

clean:
	rm -rf bin internal/specembed/gstratus.specs
