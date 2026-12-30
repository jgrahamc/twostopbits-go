# make run                          build from source and start the site
# make run DATA=/path/to/www ADDR=127.0.0.1:8081
# make run FLAGS=-archive=false     any other options

DATA  ?= www
ADDR  ?= :8080
FLAGS ?=

.PHONY: run build test clean

# This starts the built program instead of using "go run", which doesn't pass
# on a request to stop from kill or systemd and would leave the site running.
run: build
	./twostopbits -data "$(DATA)" -addr "$(ADDR)" $(FLAGS)

build:
	CGO_ENABLED=0 go build -trimpath -o twostopbits .

test:
	go vet ./...
	go test ./...

clean:
	rm -f twostopbits
