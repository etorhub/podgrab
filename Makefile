export CGO_ENABLED=1

.PHONY: fmt fmt-check vet lint test build check

fmt:
	gofmt -w .

fmt-check:
	@files=$$(gofmt -l .); \
	if [ -n "$$files" ]; then \
		printf '%s\n' "$$files"; \
		echo "gofmt would change the files above"; \
		exit 1; \
	fi

vet:
	go vet ./...

lint:
	golangci-lint run ./...

test:
	go test -count=1 ./...

build:
	go build -o /dev/null .

check: fmt-check vet lint test build
