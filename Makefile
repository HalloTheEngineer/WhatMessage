.PHONY: build build-ui test test-ui vet install uninstall smoke-ui

build:
	CGO_ENABLED=1 go build -trimpath -o ./whatmessage ./cmd/whatmessage

build-ui:
	CGO_ENABLED=1 go build -tags ui -trimpath -o ./whatmessage-ui ./cmd/whatmessage-ui

test:
	go test -race ./...
	go vet ./...

test-ui:
	go test -race -tags ui ./internal/ui/...
	go vet -tags ui ./...

vet:
	go vet ./...
	go vet -tags ui ./...

smoke-ui: build-ui
	QT_QPA_PLATFORM=offscreen timeout 30s ./whatmessage-ui --smoke-test
	QT_QPA_PLATFORM=offscreen timeout 30s ./whatmessage-ui --smoke-test --dark

install:
	./scripts/install.sh

uninstall:
	./scripts/uninstall.sh
