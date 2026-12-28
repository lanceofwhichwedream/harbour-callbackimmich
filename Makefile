VERSION ?= 1.0.0
GO ?= go

.PHONY: all test build-arm64 rpm clean

all: test build-arm64

test:
	$(GO) vet ./...
	$(GO) test -race -v ./...

build-arm64:
	mkdir -p build
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags "-s -w -X main.Version=$(VERSION)" -o build/callback-immich .

rpm: build-arm64
	mkdir -p dist/rpmbuild/{BUILD,RPMS,SOURCES,SPECS,SRPMS}
	rpmbuild --target aarch64-linux \
		--define "_topdir $(CURDIR)/dist/rpmbuild" \
		--define "_sourcedir $(CURDIR)" \
		-bb rpm/harbour-callbackimmich.spec
	cp dist/rpmbuild/RPMS/aarch64/harbour-callbackimmich-$(VERSION)-1.aarch64.rpm dist/

clean:
	rm -rf build dist
