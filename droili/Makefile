BINARY=droid

.PHONY: build test clean

build:
	go build -trimpath -ldflags="-s -w" -o $(BINARY) ./cmd/droid

test:
	go test ./...

clean:
	rm -f $(BINARY) $(BINARY).exe
