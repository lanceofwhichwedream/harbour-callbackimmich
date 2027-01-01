VERSION ?= 1.0.2
GO ?= go

.PHONY: all test vendor build-arm64 rpm clean

all: test build-arm64

test:
	$(GO) vet -mod=vendor ./...
	$(GO) test -mod=vendor -race -v ./...

vendor:
	$(GO) mod tidy
	$(GO) mod vendor

build-arm64:
	mkdir -p build
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -mod=vendor -trimpath -ldflags "-s -w -X main.Version=$(VERSION)" -o build/callback-immich .

rpm:
	mkdir -p dist/rpmbuild/BUILD dist/rpmbuild/RPMS dist/rpmbuild/SOURCES dist/rpmbuild/SPECS dist/rpmbuild/SRPMS
	tar --exclude='./.git' --exclude='./build' --exclude='./dist' \
		--transform 's,^\.,harbour-callbackimmich-$(VERSION),' \
		-czf dist/rpmbuild/SOURCES/harbour-callbackimmich-$(VERSION).tar.gz .
	GOOS=linux GOARCH=arm64 rpmbuild --nodeps --target aarch64-linux \
		--define "_topdir $(CURDIR)/dist/rpmbuild" \
		-bb rpm/harbour-callbackimmich.spec
	cp dist/rpmbuild/RPMS/aarch64/harbour-callbackimmich-$(VERSION)-1.aarch64.rpm dist/

clean:
	rm -rf build dist
