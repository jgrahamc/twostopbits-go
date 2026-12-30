# make run       get the latest code from GitHub, build it and start the site
# make start     the same without getting the latest code
# make build     only build ./twostopbits
# make test      run the tests
# make apparmor  print an AppArmor profile for this directory (see README.md)
#
# Settings can be given on the command line:
#
#   make run DATA=/path/to/www ADDR=127.0.0.1:8081 FLAGS=-archive=false
#
# or kept in a file called local.mk, which git ignores:
#
#   DATA = /path/to/www
#   ADDR = 127.0.0.1:8081

-include local.mk

DATA  ?= www
ADDR  ?= :8080
FLAGS ?=

.PHONY: run pull start build test apparmor clean

# The second make is there to use the new Makefile if that has changed too.
run: pull
	@$(MAKE) --no-print-directory start

# Without a connection to GitHub, the site still has to be able to start.
pull:
	@git pull --ff-only origin main || \
		echo "WARNING: could not get the latest code. Using the code that is here."

# This starts the built program instead of using "go run", which doesn't pass
# on a request to stop from kill or systemd and would leave the site running.
start: build
	./twostopbits -data "$(DATA)" -addr "$(ADDR)" $(FLAGS)

build:
	CGO_ENABLED=0 go build -trimpath -o twostopbits .

test:
	go vet ./...
	go test ./...

apparmor:
	@sed -e 's|PROGRAM_PATH|$(realpath .)/twostopbits|' -e 's|DATA_PATH|$(realpath $(DATA))|' apparmor.profile

clean:
	rm -f twostopbits
