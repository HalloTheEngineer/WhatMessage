.PHONY: build test install uninstall

build:
	CGO_ENABLED=1 go build -trimpath -o ./whatmessage ./cmd/whatmessage

test:
	go test ./...
	go vet ./...

install:
	./scripts/install.sh

uninstall:
	./scripts/uninstall.sh
